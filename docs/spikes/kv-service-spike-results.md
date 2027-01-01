# KV Service スパイク結果（Phase 0）

2026-12-06、`make dev`のkind（`minerva-dev`、K8s v1.37）で`scripts/spike/kv/run.sh up|probe|down`と`kv-spike.yaml`を使って確認した。設計は[kv-service-design.md](../design/kv-service-design.md)、決定は[ADR-0154](../adr/0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md)。

**実施したのはC1・C2・C3・C4・C5・C7**（理由は末尾）。

## 構成

- イメージ`valkey/valkey:8.1-alpine`（実際は Valkey 8.1.12）。Namespaceは`pod-security.kubernetes.io/enforce: restricted`
- `--save "" --appendonly no --port 0 --tls-port 6379 --aclfile /acl/users.acl --maxmemory 64mb --maxmemory-policy allkeys-lru --maxclients 1000`
- Pod: `runAsUser/Group/fsGroup: 999`、`readOnlyRootFilesystem`、capability全削除、`seccompProfile: RuntimeDefault`、`/data`は`emptyDir`（16Mi）、requests/limits: 50m・128Mi / 250m・128Mi

## C5: PSS restrictedで動くか → 動く（ただし1点注意）

- 公式イメージは**root起動**。`runAsNonRoot: true`だけだとPodは`CreateContainerConfigError`（`image will run as root`）になる。**`runAsUser: 999`・`fsGroup: 999`を明示する**。`fsGroup`で、Secretの鍵ファイル（TLS・ACL）をnon-rootが読める
- `readOnlyRootFilesystem`、`/data`の`emptyDir`、capability全削除で起動した。`/data`にRDB・AOFは作られない（`ls /data`が空）
- `Recreate`でのロールアウトは約10〜20秒（イメージは取得済み）

## C3: `app`ユーザーのACL

ACLは`aclfile`（Secretのマウント）で渡せた。`default`ユーザーは`user default off`で無効にでき、パスワード無しの`PING`は`NOAUTH`になる。

`user app on >pw ~* &* +@all -@dangerous +flushall -module`は**強すぎる**。`@dangerous`に`INFO`・`CLIENT LIST`・`KEYS`が含まれ、`INFO`を接続時に呼ぶクライアント（ioredisのready check等）が壊れる。**`+@all -@admin -module`を採用する**（ADR-0154 Decision 9のとおり）。その場合の結果:

| コマンド | 結果 |
|---|---|
| `INFO`・`CLIENT SETNAME`・`KEYS`・`MEMORY USAGE`・`FLUSHALL`・`SCRIPT FLUSH`・`FUNCTION FLUSH`・`SET/GET` | 許可 |
| `CONFIG GET/SET`・`SHUTDOWN`・`REPLICAOF`/`SLAVEOF`・`ACL *`・`BGSAVE`・`SAVE`・`FAILOVER`・`MODULE LIST`・`CLIENT LIST` | `NOPERM`（`@admin`・`module`） |
| `DEBUG` | 起動既定の`enable-debug-command no`で、ユーザーに関係なく拒否 |

- `CLIENT LIST`は拒否されるが、1テナント1インスタンスなので問題ない
- **パスワードのローテーション**: aclfileの再読込は`ACL LOAD`（`@admin`）が要る。`app`には使わせないので、**Podの再起動方式**（推奨どおり）。運用用ユーザー案は攻撃面が増えるため採らない。内容が失われることを応答と文書で明示する

## C2: TLS → 必須のまま（2026-12-06に完了）

- 自己署名CAで発行したサーバー証明書で、`--tls-port 6379 --port 0`の**TLSのみ**が動く。平文接続は`Connection reset by peer`
- **証明書の発行元**: cert-managerもDatabaseのCAも使わず、`kv-admin`（`pkg/kvsecret`）がKVStoreごとにCA（ECDSA P-256、`keyCertSign`）とサーバー証明書（SANは`<name>`・`<name>.<ns>`・`<svc>.<ns>.svc`・`.cluster.local`）を発行し、接続Secretの`ca.crt`で配る。1つのCAが他のKVStoreを保証しない
- **クライアント**（kindのPodからSecretの`ca.crt`で検証、ホスト名検証あり）: Go（valkey-go）・Node（ioredis）・Python 3.13（redis-py）のどれも`rediss`相当で接続し、SET/GET/PINGが通った。Python 3.13は`VERIFY_X509_STRICT`が既定で、CAに`keyUsage`が無いと`CA cert does not include key usage extension`で失敗する（スパイクのopenssl CAで再現）。`kvsecret`のCAは`keyUsage`を持ち、実物の証明書でこの厳格検証を通ることを確認した
- **TLSの有無の比較**（同一Pod内の`valkey-benchmark`、値1KB、kindの共有ノード）:

| 条件 | 平文 | TLS |
|---|---|---|
| 20接続のスループット（SET/GET） | 約13.8〜14.1k req/s | 約10.2〜10.5k req/s（約25%低下） |
| 20接続のp50 / p99 | 0.103 / 0.183 ms | 約0.14 / 約0.27〜0.30 ms |
| 1接続のGET p50 / p99 | 0.047 / 0.135 ms | 0.071 / 0.199 ms |

- 差は絶対値で0.1ms未満で、スループットも1KBの値で1万req/sを超える。**Decision 10（TLS必須）は見直さない**

## C1: フットプリント（`maxmemory 64mb`）

| 状態 | cgroup `memory.current` | `used_memory_rss` |
|---|---|---|
| アイドル（起動直後） | 約6.5MB | 約10MB |
| 1KBの値を約49,000キー書いて満杯（eviction 142,424キー） | 約74.5MB | 約76MB |

- 満杯でもPodのlimit 128Miの58%。**`maxmemory`の約1.17倍**で、OOM killは出ない（`oom_kill 0`）。ADRの初期案（`kv.nano`: 128Mi）は十分で、`kv.small`（256MB→384Mi）・`kv.medium`（1GB→1.5Gi）の比率1.5も余裕がある。比率の絞り込みは`small`・`medium`を実測してから
- TLSありでの`valkey-benchmark`（同一Pod内、20接続）: SET・GETともに約10,400 req/s、p50 0.127ms。`INFO`の値は測定中のkind（共有ノード）に依存するので参考値
- **未実施**: `kv.small`・`kv.medium`の実測、CPUの待機コスト、`maxclients`の根拠。プラン表（設計書4章）は確定しない。`maxclients`は暫定1,000

## 未実施と理由

- **C4（runc対gVisor）**: 2026-12-06にKind（WSL2）で実測した（下の「C4の結果」）。実クラスタ（実カーネル・実NIC）での絶対値は未確認
- **C6（Pod数のスケール）**: 単一のkindワーカーで意味のある値が出ない。Database側のcapacity-planと同じく実クラスタで測る

## Phase 1のkind実機確認（2026-12-06）

`KVStoreReconciler`だけを載せたマネージャーをkindに向けて実行し、PSS restrictedのNamespaceで確認した。

- 作成→Pod起動→`Ready`まで約15〜40秒（イメージ取得済みで約6秒）。TLSで`PING`・`SET`/`GET`が通り、`default`ユーザーは`NOAUTH`、`CONFIG`・`SHUTDOWN`・`ACL`・`MODULE`は`NOPERM`、平文ポート（`--port 0`）は拒否
- プラン変更（nano→small、`evictionPolicy`変更）でPodが作り直され、`Updating`→`Ready`、メモリlimitが384Miに
- 停止で`Stopped`、再開で`Updating/Starting`（約2秒）→`Ready`（約5秒）。**`Stopped`はPodが`Terminating`の間に出る**（Deploymentのreplicasは0のため）
- 削除でDeployment・Service・Podが消え、finalizerが外れてKVStoreも消える

## C7: `Recreate`・停止・再開の接続エラー（kind、2026-12-06）

同じNamespaceのPodから`valkey-cli`（再接続なし、1回ごとに新規接続）で0.2秒間隔にTLSで`PING`を打ち続けた。イメージ取得済みのkindでの値で、イメージ取得が要る実クラスタでは延びる。

| 操作 | 結果 |
|---|---|
| `rollout restart`（`Recreate`） | ロールアウト完了まで約1.2秒。接続失敗は約2秒の窓（`Connection refused`、続いて`Operation timed out`）。窓の外は全て`PONG` |
| 停止（replicas 0） | Podが消えるまで約1.3秒 |
| 再開（replicas 1） | Readyまで約0.9秒 |

- 窓の間は`Connection refused`（Serviceのエンドポイントが空の間）と接続タイムアウトの2種類が出る。クライアントは接続エラーを再試行する前提で書く（利用者ガイドの「再接続処理」に既に記載）
- 内容は失われる（`emptyDir`・永続化なし）ので、再起動後のキーは空
- **クライアントごとの再接続**（同じクラスタのPodから100ms間隔でGET、`rollout restart`）: Go（valkey-go）は失敗1回で約1秒後に復帰。Node（ioredis、`maxRetriesPerRequest: 1`）は失敗2回（`ECONNREFUSED`と再試行上限）で約3秒後に復帰。Python（redis-py、`socket_timeout` 2秒）は例外を出さず、内蔵のリトライで約4秒止まって復帰した。どれも**設定を足さず自動で再接続する**。ただしioredisの既定（`maxRetriesPerRequest: 20`）より小さくしていると、窓の間にエラーが呼び出し側へ出る

## C1の追加実測（`small`・`medium`、2026-12-06）

`valkey-benchmark`（TLS、値1KB、`-r 100000000`のランダムキー）で`maxmemory`まで満杯にし、`allkeys-lru`でevictionさせた。

| プラン | `maxmemory` / Pod limit | 満杯時の`memory.current` | limit比 | `used_memory_rss` | OOM kill |
|---|---|---|---|---|---|
| `kv.small` | 256MB / 384Mi | 約273MiB | 71% | 267MB | 0 |
| `kv.medium` | 1GB / 1536Mi | 約1,058MiB | 69% | 1.02GB | 0 |

- アイドルは約10MB（プランに依らず）。`maxmemory`の約1.1倍で頭打ちになり、limitを`maxmemory`の1.5倍にする比率は`nano`・`small`・`medium`のどれでも余裕がある。**プラン表（設計書4章）の値は、この3つで実測により妥当と確認した**。さらに絞る（1.25倍など）かは、実クラスタの実負荷（大きなキー・多数の接続・Lua）を見てから
- `valkey-benchmark`は`--pass`ではなく`--user`と`-a`を取る

## イメージの固定

`DefaultKVImage`は`valkey/valkey:8.1-alpine@sha256:c3b7a10e…`（マルチアーキのindexダイジェスト）に固定した。更新時はタグとダイジェストを一緒に変え、`scripts/spike/kv`で再検証する。

## C6: Pod数のスケール（kind、2026-12-06、`scripts/spike/kv/scale.sh`）

`kv.nano`と同じ形（requests 50m/128Mi、limits 250m/128Mi、`maxmemory 64mb`、PSS restricted、非TLS）のPodを1つのDeploymentのreplicasで増やした。kindはワーカー1台（allocatable 16CPU・約16GiB、ホスト共有）。

| replicas | 結果 |
|---|---|
| 10 | 4秒でReady（イメージはキャッシュ済み） |
| 30 | 4秒でReady。ホストのメモリ使用量の増分は計測のばらつき（±100MB）に埋もれた |
| 60 | **31個で頭打ち**。残り29個は`Too many pods`でPending |

- **最初に当たる上限はPod数/ノード（既定110）**。このkindでは既存のシステムPodが約70個あり、空きは約40個。メモリでもCPUでもない
- 次に効くのは**requests**。nanoのrequests 128Miを31個で約4GiB。ワーカーのrequests合計は75%に達した。実際のアイドルはPodあたり`memory.current`約10MB（`used_memory_rss`約9MB）で、requestsの約8%しか使わない。**スケジューラが見る量と実使用が10倍以上ずれる**ので、ノード数を決めるのはrequests
- 1ノード16GiBで、システムPodを引いてrequestsだけで数えると、nanoは約100個前後が上限（Pod数上限110と同程度）。smallは384Miのlimit（requestsは設計書4章のプラン表）で、requestsの合計が先に尽きる
- 未実施: 実クラスタ（複数ノード）でのIP枯渇とCiliumのエンドポイント数、`NetworkPolicy`を増やしたときのapiserver・etcdの負荷。kindの1ワーカーでは見えない

### 判断材料（未決9・11）

- 共有プランを足す理由はこの測定では出なかった（アイドルは約10MBで、`maxmemory`を使い切るまで増えない）。ただし**requests 128Mi固定のnanoは、実使用の10倍をノードに予約する**。需要が出たら、nanoのrequestsを64Miに下げる（limitは128Miのまま。Burstableになる）案を先に試す
- 1ノードあたりのPod数は`kubelet`の`maxPods`で決まる。KVStoreを数百個載せる運用にするなら、`maxPods`の引き上げか、ノード数で割る

## C4の結果（runc対gVisor、2026-12-06、Kind・WSL2、`scripts/spike/kv/c4-gvisor.sh`）

同じPod（limit cpu 1・256Mi）でValkeyと`valkey-benchmark`をloopbackで動かし、`runtimeClassName: gvisor`の有無だけを変えた（平文、`-d 64`、20万リクエスト）。共有ノード上の値なので絶対値は参考。

| 接続数 | | runc | gVisor |
|---|---|---|---|
| 50 | SET req/s | 61,709 | 8,591 |
| 50 | p50 / p99 | 0.22 / 8.0 ms | 1.02 / 67.9 ms |
| 200 | GET req/s | 59,827 | 8,153 |
| 200 | p50 / p99 | 0.92 / 42 ms | 4.26 / 72.7 ms |

- gVisorはスループットが約**1/7**、p50が約4〜5倍。ネットワークのsyscallが主因で、Valkeyのように小さいリクエストを大量に捌く用途に向かない
- **Decision 13（PodにgVisorを使わない）を支持する結果**。見直さない。実クラスタでの再測定は容量計画（C6）と合わせて行えばよい
