# Volume（RWX）スパイクの結果

実施日: 2026-12-19。対象: [ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)の段階2の前提（「スパイクの合格条件」）。

## 結論

**条件付き。段階2をそのまま進めてはいけない。** 5項目のうち、通ったのは3つ（可視性、`rename`・`fsync`、所要時間）。落ちたのは**gVisorをまたぐファイルロック**。容量の制限は、普通のNFSでは**かけられない**ことを確認した（制限のあるストレージでの検証は未実施）。

| 項目 | 結果 | 要点 |
|---|---|---|
| 書き込みの可視性 | 通った | 作成・上書き・追記・`rename`とも、別のサンドボックスに10〜14msで見える（gVisor同士、gVisorとrunc）。開いたままのfdへの追記も見える |
| `rename`・`fsync` | 通った | `rename`による置き換え（300回）で、読み手に途中の状態は見えない。`O_EXCL`の排他作成は3サンドボックスで300回中の重複なし（279+13+8）。`fsync`は0.3ms。ただし、NFSサーバー障害時の永続性は未確認 |
| ファイルロック | **落ちた** | `flock`・`fcntl`が、gVisorのPodをまたいで効かない（下記） |
| 所要時間 | 通った（条件付き） | ビルドとテストは差なし。メタデータの多い操作は7〜9倍遅いが、1秒以内 |
| 容量の制限 | **普通のNFSでは不可** | `df`はディスク全体（1007G）を見せる。1つのWorkspaceが全体を埋められる |
| Kindでの再現 | 通った | 手順と罠を下に記す |

## ファイルロック（落ちた項目）

- runc同士（kernelのNFSクライアント）: `flock`・`fcntl`とも、他のPodから取得できない（正しい動作）。
- gVisorのPodが関わると、**他のPodが同じロックを取得できてしまう**（gVisor→gVisor、gVisor→runc、runc→gVisor）。同じサンドボックス内のプロセス間では効く。gVisorのロックがサンドボックス内に閉じ、ホストのNFSへ伝わらないため。
- 影響: ADR-0176の使い方（Workspaceごとに`subPath`で領域を分ける。共有の読み取り領域は読み取り専用）では、Workspace間でロックを争う場面は出ない。gitのlockfileは`O_EXCL`なので動く。ただし、`flock`に頼るツール（SQLite、パッケージマネージャなど）を複数のWorkspaceで同じ領域に使うと壊れる。
- 対応案: 利用者向けの文書に「Workspaceをまたぐロックは効かない」と明記する。ADR-0176の決定5の分離（`subPath`）を、ロック回避のためにも必須にする。

## 所要時間（gVisor、ソースツリーだけを切り替え、キャッシュはローカル）

cobraで測定。2回の測定の傾向は同じ。

| 操作 | ローカル | 共有（NFS） |
|---|---|---|
| `git clone --shared` | 36〜40ms | 260〜264ms |
| 200ファイルの作成・`add`・`commit` | 109〜131ms | 1000〜1028ms |
| `git status` | 15〜20ms | 47ms |
| `go build`（キャッシュなし） | 6.5〜6.7s | 6.0〜6.2s |
| `go build`（キャッシュあり） | 206〜214ms | 212〜221ms |
| `go test`（初回） | 4.1〜4.5s | 4.2〜4.3s |

- ビルドとテストは、キャッシュを共有に置かない限り差がない（ADR-0176の決定6の「ビルドの出力とキャッシュはローカル」を裏づける）。
- この測定は、NFSサーバーが同じノードにあり、ネットワークを通らない。実クラスタでは、メタデータ操作がさらに遅くなる。**実クラスタで再測定する。** 大きなリポジトリ（数万ファイル）も未測定。

## 容量の制限

- 普通のNFS（`nfs-server-alpine`）では、Pod側から見える容量はサーバーのディスク全体。上限を設ける手段がない。
- ADR-0176は「容量制限の手段が無い基盤では、段階2を有効にしない」としている。XFSのプロジェクトクォータ、CephFSのクォータなど、制限できる基盤での検証が必要。

## 環境（再現の手順と罠）

- WSL2のホストで、`sudo modprobe nfs`と`sudo modprobe nfsd`が必要。`modprobe nfs nfsd`と1行に書くと、2つ目は引数と見なされて読み込まれない。
- NFSサーバーは、特権Podの`itsthenetwork/nfs-server-alpine`（NFSv4.1）。PVは静的な`nfs`ソース（`ReadWriteMany`）。`csi-driver-nfs`は使っていない（マウントの経路は同じ。動的なプロビジョニングは未検証）。
- ノードからServiceのClusterIPへのNFSマウントは、同じノードのPodだとハングする。**Pod IPを直接指定**した。実クラスタでは外部のNFSサーバーを使うので無関係。
- gVisorのPodから見たマウントは、`9p ... cache=remote_revalidating`（ホストがNFSをマウントし、gVisorのgoferが中継する）。
- `kind load docker-image`は、マルチプラットフォームのイメージでダイジェスト不一致になる。`docker save --platform linux/amd64 <image> | docker exec -i <node> ctr -n k8s.io images import -`で入れる。

## Longhorn RWX の実測（Vultr、2026-12-19）

k3s v1.37（4ノード: storage 3＋client 1、vc2）、Longhorn 1.13.1、Ubuntu 24.04。窓は約2.4時間、破棄済み（APIで0件を確認）。ログは`tmp/rwx-check/`（git管理外）。

| 項目 | 結果 |
|---|---|
| 容量 | 合格。256MiBのclaimは`df`で235520KiB、1GiB書いても満杯（100%）で止まり、隣のVolumeは無傷で書ける |
| 可視性（既定の`nfsOptions`） | **不合格。約30秒**（gVisor書き込み→runc読み取り。ノードをまたぐ・同じノードでも同じ）。NFSの属性キャッシュ |
| 可視性（`actimeo=1`） | 不合格。約1秒 |
| 可視性（`actimeo=0`） | **合格。16〜35ms**（レプリカ1・2・3、gVisor↔runc、ノードをまたぐ）。`rename`の原子性（300回で破れなし）と`O_EXCL`の排他（4つ中1つ）も合格 |
| 拡張 | 合格。1GiB→2GiB、gVisorのPodから84秒で見えた（runcの別ノードも） |
| ディスク消費（512MiB書き込み） | レプリカ1: 560MiB、2: 1121MiB、3: 1682MiB（レプリカ数に比例） |
| 常駐 | RWXのVolumeごとに`share-manager`のPodが1つ。1つあたり約90〜120MiB・数m CPU。10 Volumeで約1GB |
| share-managerの障害 | Podを殺すと約1秒で新しいPodが起動。書き込み（100ms間隔）の最大の間隔は200ms、失敗0 |
| レプリカのノードの電源断 | 書き込みの最大の間隔217ms、失敗0。該当Volumeは`degraded`になる（再構築の所要時間は未測定） |

### 所要時間（32,115ファイルのkubernetesを`git clone --depth 1`、runc）

| 構成 | 時間 |
|---|---|
| ローカルのemptyDir | 14.7秒 |
| Longhorn レプリカ3、既定のNFS（キャッシュあり） | 436秒（約30倍） |
| Longhorn レプリカ3、`actimeo=0` | 970秒（約66倍） |
| Longhorn レプリカ1、`actimeo=0` | 931秒（約63倍） |

- **レプリカ数は効かない**（1と3でほぼ同じ）。遅さの主因は、NFS経由のメタデータ往復。`actimeo=0`で約2倍に悪化する。
- 同時に走らせた測定がある（互いに少し干渉する）。比は桁で見る。
- Workspace（gVisor、client）での作業。基準はローカルのemptyDir（gVisor）:

| 手順 | 基準 | Volume（r3、`actimeo=0`） |
|---|---|---|
| `git clone`（caddy） | 5.5s | 45.5s |
| `git clone --depth 1`（kubernetes） | 30s | 970s |
| `git clone --shared` | 0.5s | （未記録） |
| `commit` | 0.4s | 7.2s |
| `go mod download` | 40s | 922s |
| `go build` | 219s | 898s |
| `go build`（キャッシュあり） | 4.6s | 191s |
| `go test` | 150s | 605s |
| `git status`（kubernetes） | 4.7s | 1849s |
| `git ls-files`・`grep`・削除（kubernetes） | 1.5〜4.1s | **中止**（`git status`が30分かかったため） |

### 判断の材料

- Longhorn RWXは、`nfsOptions`に`actimeo=0`を付ければ可視性の基準（数十ms）を満たす。付けなければ不合格（約30秒）。**有効にする時は、StorageClassにこの指定を必須とする。**
- ただし**ファイル数の多い作業は桁違いに遅い**。数万ファイルのリポジトリで`git status`が30分。数千ファイルのリポジトリでも`go build`が4倍。ADR-0176の決定6（ビルドの出力とキャッシュはローカル）は必須で、**大きなリポジトリのcloneも共有Volumeに置かない**方がよい（共有するのは成果物・小さなファイル・`git`の小さなリポジトリまで）。
- 容量・拡張・障害時の継続は合格。常駐の費用は、Volumeごとにshare-managerが約100MiB。RWXのVolume数が多い環境では効く。
- 未測定: share-managerのPod数の上限、レプリカ再構築の所要時間、`actimeo`を0以外にした時の中間値（`lookupcache=none`＋`acregmax`だけ延ばす等）、ZFS＋NFS（`democratic-csi`）との比較。

## bare リポジトリの共有（Longhorn RWX、Vultr、2026-12-19・2回目の窓）

作業ツリーは各Workspaceのローカルに置き、共有Volumeには**bareリポジトリだけ**を置く案（以下「A案」）の測定。対象はminerva自身（追跡7,075ファイル、`.git` 216MB・pack 38個）。Volumeはレプリカ3・`actimeo=0`。WorkspaceはgVisor（client）、基準は同じ手順を**ローカルのbareコピー**に対して行ったもの。

| 手順（1つのWorkspace） | Volume上のbare | ローカルのbare |
|---|---|---|
| `git clone --shared`（作業ツリーはローカル） | 5.2秒 | 3.0秒 |
| `git clone`（全コピー） | 15.8秒 | 3.8秒 |
| `git status` | 1.0秒 | 0.8秒 |
| `git log -n 500` | 1.3秒 | 0.1秒 |
| `git push`（commit 1つ） | 3.0秒 | 0.3秒 |

- **4つのWorkspaceが同時に**（gVisor 2・runc 2）clone→commit→同じbareへpushしても、全部成功し、`git fsck`にエラーなし、ブランチ5つが揃った。同時だと`push`は約5秒、`clone --shared`は5〜8秒。
- **push→別ノードで見えるまで**: ノード間の時計のずれ（±60ms）に埋もれる小ささ（測定値 −62〜+11ms、15回中13回）。ref更新の`rename`は、この規模では問題なし。
- bareのVolumeへの転送（`kubectl cp`、216MB）は30秒。

### 参考: 作業ツリーをVolumeに置く場合のマウントオプション（minerva 7,075ファイルの`git clone`）

| `nfsOptions` | checkout | `git status` | 可視性 |
|---|---|---|---|
| `actimeo=0`（基準） | 197秒 | 13.3秒 | 16〜35ms（合格） |
| `actimeo=0,nconnect=8` | 203秒 | 12.7秒 | （未測定） |
| 既定（キャッシュあり） | 121秒 | 1.1秒 | 約30秒（不合格） |

- `nconnect=8`は効かない（往復の回数が支配的で、接続数ではない）。
- ローカルでは約4秒。Volumeに置くと30〜50倍。**作業ツリーはVolumeに置かない**。
- 前の窓の「ファイル数に比例する」という見積りは、checkoutでは合った（kubernetes 970秒×7/32≒210秒。実測197秒）。`git status`は見積りより大幅に良く、13秒だった。

### 結論

- **A案（共有のbare＋ローカルの作業ツリー）は、minerva規模で実用的。** どの手順も数秒〜十数秒で、同時のpushも安全。
- 同じ構成で作業ツリーまでVolumeに置くと、clone 200秒・`git status` 13秒（kubernetes規模では30分）。置かない。
- 未測定: 数万ファイルのリポジトリのbare（packが大きい場合のclone）、pushの競合（同じブランチへの同時push）、`git gc`をVolume上で行う時の影響。

## 次の判断

1. 実クラスタのRWX基盤を決めて、容量制限と、ネットワーク越しの所要時間を測る（段階2の前提のうち、残りはここだけ）。
2. ロックの制約を、ADR-0176の「リスク」と利用者向けの文書に追記する。
3. 上の2つが通れば、段階2のTODOを起こす。容量を制限できる基盤が得られなければ、段階2は作らない（ADR-0176の決定2）。
