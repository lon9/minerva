# ADR-0176: 永続ボリューム（Volume）をEnvironmentのリソースとして足し、ApplicationとWorkspaceにマウントする

**Date**: 2026-12-19
**Status**: accepted（2026-12-19。段階1を承認。段階2はスパイクの合格が条件。未決の項目は実装前に決める）
**Deciders**: lon9, Claude

## Context

EnvironmentのResourceQuotaは`persistentvolumeclaims`を0に固定している（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。状態は専用のサービスに寄せる方針で、データはDatabase（CNPG、[ADR-0116](0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)）、オブジェクトはStorage、揮発的なものはKV（[ADR-0154](0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md)）が持つ。ファイルとして残す永続領域だけが無い。ADR-0084は、この固定を理由にPVCによるビルドキャッシュを退けた。DBのPVCだけが、DBのクォータとして例外に加算されている（[ADR-0117](0117-database-connection-in-cluster-only-with-secret-reference-and-credentials-permission.md)）。

需要は2つある。

1. **Applicationのファイル領域。** SQLiteや組み込みKV、アップロードの一時領域、ファイルを前提にした既存アプリの移行。
2. **ApplicationとWorkspaceの間のファイル共有。** Phase 5（並列開発、[agent-platform-design.md](../design/agent-platform-design.md) 5.1）で、オーケストレータのApplicationがリポジトリを持ち、Workspaceで作業させたい。今は作業場所への転送が1回4MiBで、Storageを経由する経路も無く、大きなリポジトリでは重い。Gitの資格情報をWorkspaceに置かない方針（7章）も、外でcloneして共有する形なら守れる。

Workspaceは、任意のコードが動き、通信は既定で全拒否で、ファイルは残さない（[ADR-0161](0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)）。書き込める共有領域は、この隔離に穴を開ける。そのため、共有は範囲を絞った形でだけ許す。

gVisorはボリュームの共有を妨げない（kubeletがホストでマウントし、gVisorが中へ見せる）。ただし、複数のPod間の書き込みの可視性、ファイルロック、小さなファイルの大量アクセスの速度は、gVisorで未確認である。

## Decision

1. **`Volume`をEnvironmentのリソースとして足す。** 実体はKubernetesのPVCで、読み書きのデータ経路にminervaのプロセスは入らない。常駐するサービスは増やさない。APIはApplication Serviceに`VolumeService`として足す（Job、GitCredentialと同居。マウント先がApplicationで、レプリカ数などの検証も同じ場所でできる）。実体はDatabaseと同じくCRDにし、orchestratorが作り、Quotaに加算する（`environment_database_quota.go`と同じ形）。PVCはNamespace単位なので、VolumeをマウントするApplicationとWorkspaceは**同じEnvironmentに作る**必要がある（別Environmentのものには渡せない）。
2. **段階を分ける。**
   - **段階1: RWOのVolume。** Applicationの永続ボリュームとして、**単独で出せる**。Workspaceとの共有やRWXの基盤、gVisorのスパイクを待たない（今のStorageClassのRWOで足りる）。Applicationに1つ以上マウントできる。制限は次のとおり。レプリカは1（複数レプリカ、カナリア、Blue/Greenとは併用できず、作成時に拒否する）。停止しても残る（[ADR-0086](0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md)）。削除保護を持つ（Databaseと同じ考え方）。バックアップは提供しない（消えて困るデータはDatabaseかStorageに置く）。
   - 段階1のVolumeは、Workspaceにはマウントしない（RWOは同じノードでしか共有できず、制約が多い）。
   - **段階2: RWXのVolumeとWorkspaceへのマウント。** 下の「スパイクの合格条件」を満たしてから進める。条件を満たさなければ、段階2は作らない。
3. **既定は無効のままにする。** `persistentvolumeclaims`の既定は0のまま、Volumeを作った分だけ加算する。容量と個数の上限はEnvironmentのQuotaで持つ。省リソースの方針から、使う人だけが費用を持つ形にする。
4. **TaskがVolumeを所有できる。** 作成の要求に`task_id`を指定すると、Taskが閉じる時にVolumeも削除される（[ADR-0157](0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)の2段階目と同じ仕組み）。指定には削除の権限も要る。削除保護があるVolumeは残り、Taskが理由を示す。
5. **Workspaceへのマウントは、サーバーがパスを決める。**
   - Workspaceに見せるのは、Volumeの全体ではなく、`task_id`から組み立てたサブディレクトリ（`subPath`）だけにする。利用者が`subPath`を指定することはできない（`..`などで他のタスクの領域へ抜けるため）。
   - この分離は、ロックの回避のためにも**必須**にする。gVisorのPodをまたぐ`flock`・`fcntl`は効かない（下の「リスク」、[スパイク結果](../spikes/volume-rwx-spike-results.md)）ので、同じ領域を複数のWorkspaceに書き込み可でマウントする構成は作らない。共有してよいのは読み取り専用の領域だけにする。
   - 他のWorkspaceのファイルは、マウントの範囲に含まれないので見えない。ファイルの権限（UID）は全Workspaceで同じになるので、権限では分けない。より強い隔離が要る場合は、タスクごとにPVを分ける。
   - 共有の読み取り領域（ベースのリポジトリのオブジェクトなど）は、**読み取り専用**でマウントする。
6. **推奨する使い方（この仕組みの上に利用者側で作る。プラットフォームには入れない）。** 共有するのは**元のソースのbareリポジトリと、結果のgit bundle**だけにし、作業ツリーは共有しない（実測で、作業ツリーをVolumeに置くと30〜50倍遅い。下の「実クラスタの基盤での測定」）。
   - Applicationが、元リポジトリを`shared/`にbareで置く（`git clone --bare`、`git gc`済み）。
   - Workspaceは、`shared/`（読み取り専用）から`git clone --shared`で、**Workspace自身のローカルのディスク**に作業ツリーを作る。ビルドの出力とキャッシュもローカルに置く。
   - 結果は、書き込み可の自分の領域（`tasks/<task_id>`）に**git bundleのファイル1個**として書く。Applicationは、通常ファイルであることと大きさを確かめて自分の領域にコピーし、`git bundle verify`の後にfetchして、commitの検証とpushを行う。Gitの資格情報はApplicationだけが持ち、Workspaceには置かない。
   - 結果をbareリポジトリへpushさせない（2026-12-21に変更）。そのリポジトリはWorkspaceが`config`、hooks、`objects/info/alternates`を書き換えられ、fetchするとApplicationのコンテナで読まれる。bundleはcommitと参照名だけを運ぶ。`fetch`は別のリポジトリを指すファイル（gitfile）もたどるので、`git bundle verify`を省かない。実装の例は`apps/agent-orchestrator/internal/gitrepo`。
   - `git worktree`は、`.git`への絶対パス参照のため使わない。
7. **専用の権限キーを設ける。** Volumeの作成（`volume.create`）、Applicationへのマウント（`volume.mount`）、Workspaceへのマウント（`volume.mount-workspace`）を別の権限にする。Workspaceへのマウントはadminの段に置き、writerに自動では含めない（書き込み可能な共有領域が、隔離の穴になるため）。
8. **ストレージの基盤はクラスタの設定で選ぶ。** StorageClassはプラットフォームで1つに固定する（Projectごとには選ばせない。容量や保証が割れるため）。RWXには、NFS（`csi-driver-nfs`など）、CephFS、LonghornのRWX、クラウドの共有FSのいずれかが要る。minervaは特定のものを前提にしない。

### スパイクの合格条件（段階2に進む前）

gVisorのPodを2つ、同じRWXのボリュームにマウントして、次を確かめる。

- 片方の書き込みが、もう片方にどれだけ遅れて見えるか（gVisorのキャッシュの影響）。
- `rename`、`fsync`、ファイルロックが、runcと同じに動くか。
- `git clone --shared`、`go build`、`go test`の所要時間が、ローカル領域と比べて許容できるか。
- 容量の制限（XFSのプロジェクトクォータやCephFSのクォータ）で、1つのWorkspaceが共有領域を埋めても、他に影響しないか。
- Kindで再現できるか（NFSサーバーのPodと`csi-driver-nfs`）。できなければ、実クラスタでのみ確認する。

### 実クラスタの基盤での測定（2026-12-19、Longhorn RWX、Vultr）

詳細は[スパイク結果](../spikes/volume-rwx-spike-results.md)。

- **容量の制限は効く**（PVCの大きさで止まり、隣のVolumeは無傷）。拡張も通った（1→2GiB、84秒）。
- **可視性は`nfsOptions`で決まる。** Longhornの既定は約30秒で不合格。`actimeo=0`を付けると16〜35msで合格する。**RWXを有効にするStorageClassには`actimeo=0`を必須とする。**
- **メタデータの多い作業は桁違いに遅い。** 7千ファイルの作業ツリーをVolumeに置くと、cloneが約200秒（ローカル約4秒）。3万ファイルでは約970秒、`git status`が30分。レプリカ数や`nconnect`は効かない。NFSの往復が支配的で、可視性とのトレードオフ（`actimeo`）でもあるため、基盤を変えても根本には消えない。
- **bareリポジトリの共有は実用的**（minerva規模、216MB・pack 38個）: `clone --shared` 5秒、`push` 3秒、4つの同時pushも安全、pushの可視性は計測できないほど小さい。決定6はこの結果による（結果の受け渡しは、後でbareへのpushからbundleに変えた）。
- 常駐の費用: RWXのVolumeごとにshare-managerのPodが約100MiB。

結果（2026-12-19、Kind、[スパイク結果](../spikes/volume-rwx-spike-results.md)）: 可視性・`rename`・`fsync`・所要時間は通った。**ファイルロックは落ちた**（gVisorのPodをまたいで効かない。対応は決定5の`subPath`必須化と文書化）。容量の制限は普通のNFSではかけられず、制限できる基盤での検証が残る。

## 段階1で決めたこと（2026-12-19、決定2への追記）

実装の着手前に、段階1の範囲を次のように決めた。詳細は[volume-implementation-todo.md](../todo/volume-implementation-todo.md)。

- **拡張を段階1に含める**（縮小は拒否）。`allowVolumeExpansion`のStorageClassが前提で、拡張できなければ`Volume`のstatusの理由が`ResizeFailed`になる（`UpdateVolume`は拒否しない）。
- **Jobにもマウントできる**（Functionにはマウントしない）。Jobは同じVolumeを使う他のJobや使用中のApplicationがあると作成時に拒否し、`concurrency_policy: ALLOW`と併用できず、手動実行は他の実行が残っている間は拒否する。
- **容量の上限は定数**: 1個10GiB、Environmentあたり合計50GiB、Projectあたり20個（実測の根拠なし）。クラスタ容量（`capacity_units`）には、容量によらず1個1ユニットで加算する。
- **使用中のVolumeは削除できない**（`FAILED_PRECONDITION`）。削除保護とは別の検査。削除保護のVolumeがあるEnvironmentは、Databaseと同じく`OnEnvironmentDeleted`が拒否する。ただしProjectの削除では、Volumeの削除保護を見ない（2026-12-24）。
- **権限キー**は既存の`application.<リソース>.<動作>`に合わせ、`application.volumes.read/write/delete`と、Applicationとジョブへのマウントに要る`application.volumes.mount`にした。

## 未実装（2026-12-19時点）

段階1のAPI（Application Service）まで実装済み。残りは[volume-implementation-todo.md](../todo/volume-implementation-todo.md)。

- [ ] スパイク（上の合格条件）と、結果の記録
- [ ] Volumeのproto、置き場所の決定、IAMの権限キー
- [ ] ResourceQuotaの加算（`persistentvolumeclaims`と容量）、VAP/PSSの確認
- [ ] orchestratorのPod生成にボリュームのマウントを足す（Application、Workspace）
- [ ] Taskによる所有と削除、削除保護
- [ ] Meteringの計上（停止中もPVCは残る）
- [ ] CLI・SDK・Console・MCPの更新（3言語のSDKを同じ変更で直す）

## Alternatives Considered

### Alternative 1: 今のまま（ファイルは転送で渡す）
- **Pros**: 変更なし。隔離が強い。
- **Cons**: 大きなリポジトリで重い（4MiBずつの分割、毎回の送信）。Applicationが永続的なファイル領域を持てない。
- **Why not**: 需要がある。ただし、小さなリポジトリなら今の`ws.sh`で足りるので、段階2の価値はスパイクの結果と利用の実態で判断する。

### Alternative 2: ベースをイメージに焼き、`git bundle`の差分だけ送る
- **Pros**: プラットフォームの変更が要らない。隔離が変わらない。
- **Cons**: イメージの作り直しの運用が要る。依存が変わると作り直しが先に要る。使い勝手が悪い。
- **Why not**: 段階2の代替ではなく、併用できる。Volumeが作れるまで、あるいは作らない場合の現実的な手段として残す。

### Alternative 3: 新しいファイルサービスを作る
- **Pros**: ファイルの内容をAPI経由で読み書きでき、ブラウザの閲覧や署名付きURLも提供できる。
- **Cons**: 常駐が増える（省リソースの方針）。データ経路にminervaが入る。
- **Why not**: 需要は、マウントできるファイル領域であり、APIでの読み書きではない。API経由の需要が出たら、Storageの拡張として別に検討する。

### Alternative 4: Workspaceの中でGitを取得する（clone）
- **Pros**: 共有領域が要らない。
- **Cons**: インターネット許可が要り、宛先を絞れない。プライベートなリポジトリは資格情報の置き場所がない。
- **Why not**: 資格情報をWorkspaceに置かない方針と合わない。`CreateWorkspace`にソースの指定を足し、init containerが取得する案は、別のADRで扱う。

## Consequences

### Positive
- Applicationが状態をファイルで持てる。Database、KV、Storageで足りない用途を覆える。
- ApplicationとWorkspaceの間で、大きなリポジトリを転送せずに共有でき、Gitの資格情報をWorkspaceに置かずに済む。
- Taskの仕組みに乗るので、後片付けのコードが増えない。
- 新しい常駐サービスが要らない。

### Negative
- ADR-0081の「PVC 0」と、ADR-0161の「ファイルは残さない」を、条件付きで変える。
- RWXのストレージ基盤が、運用の前提に加わる（NFSのサーバーは単一障害点になりうる。CephFSは重い）。
- Volumeを使うApplicationは、カナリア、Blue/Green、複数レプリカが使えない（すべてRWXなら複数レプリカを使える形に[ADR-0191](0191-applications-with-only-rwx-volumes-may-run-several-replicas.md)で変更）。マルチクラスタでは、Volumeがクラスタに固定される（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)の「移動は許さない」と整合する）。
- 3言語のSDK、CLI、MCP、Consoleの更新が要る。

### Risks
- **隔離の弱まり。** 書き込み可能な共有領域は、Workspace内のコードがApplicationやほかの利用者に影響する経路になる。緩和は、決定5と7（サーバー決定のパス、読み取り専用の共有、別の権限）と、Applicationが共有ファイルを検証してから使うこと。Applicationがその内容をそのまま実行・読み込みする作りは禁止する、と利用者向けの文書（`volumes.md`）に書く。`flock`に頼るツール（SQLite、一部のパッケージマネージャなど）を共有領域に置かないこと、ロックが要る作業はローカル領域で行うことを案内する。
- **容量の枯渇。** NFSは標準ではディレクトリごとの容量制限がない。1つのWorkspaceが全体を埋められる。容量制限の手段が無い基盤では、段階2を有効にしない。
- **性能。** 共有FSでの小さなファイルの大量アクセスは遅い（実測済み。上の測定）。作業ツリーとビルドの出力は共有領域に置かず、共有するのはbareリポジトリのような少数の大きなファイルに限る。
- **データの消失。** Volumeの削除、Taskの期限での削除で、データが消える。バックアップは対象外とし、正本はGitのリモートに置く、と明記する。バックアップが要る利用者はDatabaseかStorageを使う。
- **`git gc`による破損。** `--shared`のcloneは、共有のオブジェクトストアが`gc`や`prune`されると壊れる。使い方の文書で禁止し、完了したタスクは`--dissociate`してから`gc`する。
- **gVisorのファイルロック。** スパイク（2026-12-19、[結果](../spikes/volume-rwx-spike-results.md)）で、可視性・`rename`・`O_EXCL`は通ったが、`flock`・`fcntl`のロックはgVisorのサンドボックスをまたいで効かないことが分かった。`subPath`でWorkspaceごとに領域を分ける（決定5）ので影響は小さいが、同じ領域を複数のWorkspaceが`flock`で調停する使い方は壊れる。利用者向けの文書に書く。容量の制限は、普通のNFSではかけられなかった（ストレージ基盤の選定が残る）。

## 未決（承認が要る）

決定済み（2026-12-19、提案をユーザーが了承）: 置き場所はApplication Service、リソース名は`Volume`、権限キーは決定7、StorageClassはプラットフォームで1つ、マルチクラスタでは作成時に配置クラスタを決めて固定する（ADR-0097）。

- 複数レプリカのApplicationがRWXのVolumeを共有する使い方（決定2の段階2はWorkspaceへのマウントが前提で、これは扱っていない）。必要なら段階2に足し、スパイクに複数Podからの同時書き込みを加える。
- 容量の既定値とQuotaの上限。初期値の案は、Volume 1個あたり上限10GiB、Environmentあたり合計50GiB（根拠となる計測なし）。
- Taskの寿命より長いEnvironmentにVolumeを置く場合に、`task_id`で所有させるか。Taskが作るEnvironmentの中のVolumeは、Namespace削除で消えるので追加の仕組みは要らない。
