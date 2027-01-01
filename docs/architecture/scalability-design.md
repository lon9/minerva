# スケーラビリティ設計（全サービス）

2026-11-07 起草。目的は「どのサービスも、負荷が増えたときに**構成の追加**（レプリカ・ノード・クラスタ）で対応でき、コード変更を要しない」状態にすること。個別サービスの設計書に散らばっていた規模の見積もりを横断して置き、足りない箇所を洗い出す。ここに書いた数字のうち「前提」と付けたものは実測前の仮置きで、実測で見直す。

関連: [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)（ワークロードクラスタの複数化）、[multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)、[audit-log-design.md](../design/audit-log-design.md)（7章に流量の見積もり）、[database-service-capacity-plan.md](../spikes/database-service-capacity-plan.md)（Database の容量計画）。

## 1. 前提とする規模

| 項目 | 値 | 出典 |
|---|---|---|
| Project 数 / User 数 | 10 万 / 10 万 | audit-log-design.md |
| 1 ワークロードクラスタの容量 | 50,000 単位（Application 1 = 1 単位、Function は暫定 1 単位・3,000 件上限） | ADR-0097 |
| 監査イベント | 平均約 25 件/s、ピーク 500 件/s 以下、ベンチ目標 1 万件/s | audit-log-design.md |
| ワークロードクラスタ数 | 前提: 2 から始め、Project 数に応じて追加 | 本書 |

全体の方針は **「Platform はハブとして水平に増やし、テナントのワークロードはクラスタ単位で分割する」**。これは ADR-0097 の延長で、本書はその外側（Platform の各部品）を埋める。

## 2. スケールの軸（4 種類）

| 軸 | 増やすもの | 対象 |
|---|---|---|
| A. ステートレスの水平 | Pod のレプリカ | Go の `*-admin` 全般、Traefik、workload-auth |
| B. ステートフルの階段 | 接続プール → 読み取りレプリカ → DB の分離 → シャード | Postgres、Valkey、NATS、ClickHouse |
| C. データ面の分散 | volume / S3 ゲートウェイ / キャッシュ | SeaweedFS、zot |
| D. クラスタ単位の分割 | ワークロードクラスタ | Application / Function / Database / 各 controller |

## 3. 現状の確認（2026-11-07、チャートとコードから）

- Go のサービスは `replicas: 2`（ai-admin、iam-authz、storage-admin など）。HPA・PodDisruptionBudget・topologySpreadConstraints は、調査時点（2026-11-07）では 1 つも無かったが、**ステートレスなチャートには実装済み**（6 章 1。`autoscaling.enabled` は既定 off。zot は単一前提のため対象外）。独自指標の供給元（prometheus-adapter / KEDA）は未導入で、HPA は CPU 指標のみ。
- Postgres は CNPG の 1 クラスタ（primary 1 + replica 2）で、サービスごとに DB を分ける構成。書き込みは primary 1 台に集まる。
- SeaweedFS は master / volume / filer が各 1 レプリカ、zot は 1 レプリカ（BoltDB が Pod ごとの emptyDir で、GC が単一前提）。
- ClickHouse は 1 シャード × 2 レプリカ。レプリカは増やせるが、リシャードはできない（チャートのコメント、ADR-0044）。
- controller 群（orchestrator / build-controller / routing-controller / storage-controller）は、マネージャの leader election が未設定だった（確認済み、2026-11-07）。`database_tombstone_sweeper.go` の `NeedLeaderElection` も実質無効だった。**対応済み**: `pkg/leaderelect` が `LEADER_ELECT` / `POD_NAMESPACE` から選出を有効にし、各チャートは `replicas` が 1 を超えると自動で有効にする（Lease は `workload-rbac` の ClusterRole に追加）。既定は 1 レプリカのまま。
- `database` / `function` / `workloadobs` / `build` は `ClusterIDs()` を順に回して集約する。クラスタ数に比例して遅くなる作りかもしれないとして調査したが、**対応済み**（`pkg/usagesource.ForEachCluster` で上限 8 並列・クラスタ別 30 秒、失敗は `PartialFailures`。5 章「クラスタ集約」）。

## 4. サービス別のスケール方式

### 4.1 ステートレスな Go サービス（軸 A）

対象: iam-admin、iam-authz、project-admin、organization-admin、notification-admin / worker、audit-admin / writer、storage-admin、registry-admin、config-admin、application-admin / webhook、release-admin、build-admin、workloadobs-admin、database-admin、metering-admin、ai-admin、pubsub-admin、function（admin）、routing-admin、mcp-adapter、workload-auth、web-console。

- **共通の追加物**: 全チャートに HPA（CPU を既定、下表のサービスは独自指標）、PDB（`minAvailable: 1`）、`topologySpreadConstraints`（ノード・ゾーン）、`resources.requests` を入れる。共通部分は library chart か共通テンプレートにまとめ、サービスごとの差は values に置く。
- **独自の指標を使うもの**（**決定 2026-11-07**: 当面は CPU 指標のみで始め、指標の供給元は決めない。採用条件は、[実装TODO](../todo/scalability-implementation-todo.md) 5 章の実測で CPU では詰まりを検知できない実例が出たとき（最有力は LLM 待ちで CPU が低いまま詰まる ai-admin / mcp-adapter）。その時点で、独自指標を使うサービスが 2〜3 個なら prometheus-adapter（1 Pod、チャートの HPA と `extraMetrics` をそのまま使える）、サービス別のクエリが多いなら KEDA（Pod 3 つ、ScaledObject が HPA を作るため該当サービスのチャートの HPA は止める）。どちらでも先に Platform の Prometheus で各サービスの指標を収集しておく必要があり、現状は未確認）:

| サービス | 理由 | スケール指標（案） |
|---|---|---|
| iam-authz | 全リクエストの CheckPermission が通る最熱経路。node agent の UDS キャッシュで Pod 内の呼び出しを減らしている（ADR-0012） | 同時 RPC 数、p99 レイテンシ |
| audit-writer | ingest。実測で約 5.6 万件/s（perf 計画 Phase B） | 受信件数/s の容量比 30% でスケールアウト開始（audit-log-design.md） |
| notification-worker | FanOut が Postgres への書き込みに律速される | キュー滞留、FanOut 所要時間 |
| mcp-adapter / ai-admin | LLM 呼び出しの待ち時間が長く、CPU が低くても詰まる | 同時リクエスト数 |

- **単一インスタンス前提のループ**: metering の collector、pubsub の converger、各 CronJob は、2 レプリカで二重に動いても安全か（leader の有無・冪等性）を表にして確認する（[実装TODO](../todo/scalability-implementation-todo.md) 5 章の項目）。

### 4.2 Postgres（軸 B、最大の集中点）

全サービスが同じ CNPG クラスタの primary に書く。DB を分けてあるので、**構成の変更だけで階段を上れる**ようにしておく。

1. **接続数の上限を作る**（`postgres` チャートに `pooler.enabled` で実装済み、既定 off、2026-11-07。session モード既定、接続先は `<clusterName>-pooler-rw`。dev は `DEV_PG_POOLER=1 stack.sh up` で pooler を有効にし、全サービスの DSN を `postgres-pooler-rw` に切り替える（session モードのみ。実機未確認）。本番の接続先は DSN の Secret のホスト部分で切り替える。transaction モードは `pooler.transaction.enabled` で 2 つ目の Pooler（`<clusterName>-pooler-tx-rw`）を足す。LISTEN（notification-admin / worker）とセッション単位の advisory lock（metering-admin のリーダー、project-admin の削除ロック、audit-admin の archive、audit ClickHouse の apply）を使うサービスは session のまま、それ以外は DSN の接続先を tx に向け `default_query_exec_mode=cache_describe` を付ける。iam-authz のパイロットは `DEV_PG_TX_POOLER=1 stack.sh up`（`DEV_PG_POOLER` を含意し、tx の Pooler を有効にして iam-authz だけ Secret `iam-authz-database`（tx の DSN＋`cache_describe`）に向ける。iam-admin は session のまま。テストは `pooler_test.go`。**実機確認（2026-11-07、`DEV_PG_TX_POOLER=1 WORKLOAD_FEATURES=database DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2 stack.sh up`）**: Pooler 2 つ（`postgres-pooler-rw` / `postgres-pooler-tx-rw`）が active、iam-authz の Secret `iam-authz-database` は `postgres-pooler-tx-rw` 宛て＋`default_query_exec_mode=cache_describe`、Pod は Running。CLI の `project list` を 5 回流して全て成功し、iam-authz のログと tx Pooler（pgbouncer）のログに prepared statement 系のエラーは 0 件。primary への接続は Pooler 2 Pod 分の 2 本だけ。**追加確認（2026-11-07）**: 起動直後は iam-authz が primary に 1 本も接続しておらず（遅延接続＋権限キャッシュで DB に届かない）、tx Pooler の `SHOW STATS` にもアプリ DB の行が無かった。`project get` を流すと primary に `iam` ユーザーの接続が tx Pooler Pod の IP から現れ、`SHOW POOLS` に `iam` が transaction モードで載り、`SHOW STATS` は `iam` で xact=2 / query=2、iam-authz のログにエラー無し。PgBouncer 管理コンソールは Pod 内で `psql -h /controller/run -p 5432 -U pgbouncer pgbouncer` で入れる。**未確認**: 負荷下での挙動）。残りのサービスへの展開は実機で通ってから）: CNPG の Pooler（PgBouncer）を primary 前に置く。レプリカ数 × プール数が `max_connections` を超える前に入れる（HPA で Pod が増えると接続数も増えるため、HPA と同時に必須）。
2. **読み取りを replica へ**: すでに `iam_authz_readonly` ロールがある。読み取り中心のサービス（iam-authz、各 List 系）に `-ro` サービスを使わせる設定を values で切り替えられるようにする。
3. **重い DB を別の CNPG クラスタに分離**: 候補は iam、hydra、notification、metering。`databases` を一覧に持つ現行構成なので、`postgres` チャートを複数リリースにして接続先を values で変える。
4. **それでも足りない場合**: 個別 DB のパーティション（audit は ClickHouse なので対象外、notification の通知テーブルが候補）。

**決定（2026-11-07）**:
- **接続数の根拠**: `max_connections` は未設定で CNPG の既定（100）のまま。各サービスのプール上限は 1 Pod あたり 5 前後で、DB を使う約 25 サービス × 2 レプリカの概算は約 250 接続（HPA 前でも超える見込み、概算）。session モードはクライアントが接続を保持する間サーバー接続も占有するため接続数をほぼ減らさず、減らせるのは transaction モードだけ。
- **transaction モードの適用範囲**: LISTEN・advisory lock を使わないステートレスなサービスを tx に向ける。最初のパイロットは iam-authz（最も熱い経路で HPA の最初の対象）。実機で通ったら残りに広げる。session のまま残すのは notification-admin / worker、metering-admin、project-admin、audit-admin。
- **tx モード展開の調査（2026-11-07、コードから）**: LISTEN・advisory lock・セッション SET を使わない候補は organization-admin / routing-admin / pubsub-admin / ai-admin（`pg_advisory*`・`LISTEN`・`set_config` を grep して該当なし。pubsub / routing の `SKIP LOCKED` はトランザクション内で完結するので tx モードで安全）。ただしこの 4 つは起動時に `db/<svc>.Migrate(cfg.DatabaseURL)` を同じ DSN で実行する。golang-migrate は `pg_advisory_lock` を取るため、tx Pooler 経由だとロックと解放が別の backend に当たりうる。したがって **DSN の Secret を tx に向けるだけでは展開できない**。必要なのは、マイグレーション専用の接続先（session Pooler か primary 直結。例 `<SVC>_MIGRATE_DATABASE_URL`、未設定なら `DATABASE_URL`）をサービスごとに分けるコード変更（4 サービスの cmd 設定・チャート・`.env.example`）。iam-authz がパイロットで足りたのは、マイグレーションを iam-admin / migrate Job が担い、自身は実行しないため。**実装済み（2026-11-07、実機未確認）**: 4 サービスに `<SVC>_ADMIN_MIGRATE_DATABASE_URL`（任意、未設定なら DATABASE_URL）とチャートの `migrateUrlSecretRef`（routing / pubsub は `config.migrateDatabaseURLSecretRef`）を追加。dev は `DEV_PG_TX_POOLER=1` で `<db>-tx-database`（tx の DSN）を実行時に、従来の session の `<db>-database` を migrate に使う（`TX_SERVICES`、テストは `pooler_test.go` / `deploy/helm`）。**実機確認（2026-11-07、`DEV_PG_TX_POOLER=1 WORKLOAD_FEATURES=database DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2 stack.sh up`、先に `redeploy.sh` で 4 サービスを再ビルド）**: 4 つとも Running で、DATABASE_URL は `<db>-tx-database`、MIGRATE_DATABASE_URL は `<db>-database`。ログの error / prepared statement は 0 件。`pg_stat_activity` で routing・pubsub・organization の接続元が tx Pooler Pod の IP に現れた。organization の作成（CLI）と pubsub の Topic 作成が通り、Topic は PENDING → ACTIVE（収束ループが tx 経由で動作）。**ai-admin も確認済み（2026-11-07）**: 新規 Project で `project services enable ai` 後に `ai status` ×3 と `ai usage` が通り、`pg_stat_activity` の `ai` ユーザーの接続元は tx Pooler Pod の IP（10.244.1.172）で、ai-admin のログに error / prepared statement は 0 件（DATABASE_URL は `ai-tx-database`、MIGRATE は `ai-database`）。**iam-admin も tx に展開（2026-11-07）**: マイグレーションは別 Job（`iam-admin migrate`、pre-install hook）なのでコード変更は不要で、チャートの `migrationJob.databaseUrlSecretRef` を session の `iam-database` に残し、実行時の `database.urlSecretRef` だけ `iam-tx-database` にした（`TX_SERVICES` の種別 `migrationJob`、テスト `TestTxPoolerSelfMigratingServicesKeepASessionMigrateURL`）。実機（`DEV_PG_TX_POOLER=1 stack.sh up`）で Pod は `iam-tx-database`、`pg_stat_activity` の `iam` 接続元は tx Pooler Pod、CLI で Project 作成→get×3→削除を10回流して全て成功し、iam-admin と tx Pooler のログに iam 関連のエラー・prepared statement 系は 0 件。**並列負荷の確認（2026-11-07、`DEV_PG_TX_POOLER=1` の兼用スタック、CLI〔`kind` プロファイル〕で作成→get×3→削除）**: 4 並列×5 回（20 件）と 8 並列×8 回（64 件、320 呼び出し）の全てが成功し、iam-admin と tx Pooler 2 Pod のログに error / prepared statement 系は 0 件（Traefik の 429 も出なかった）。前セッションで最初の試行が全滅した件（tx Pooler のログに該当 215 行）は再現せず、原因は特定していない。確認用スクリプトの罠: `-o json` を付けても `project create` は JSON を出さず `Created project "…" (id …)` のテキストなので、id はそこから取る。より高い並列と実行時間の長い負荷は未確認。並列 CLI は単一使用の refresh token を同時に更新して `invalid_grant` になることがある（Pooler とは無関係。長い並列実行の前にトークンを更新しておく）。**audit-writer も tx に展開（2026-11-07）**: Postgres は保持ポリシーの読み取りだけで、マイグレーション・advisory lock・LISTEN・SET を使わない（`cmd/audit-writer`、`services/audit` を grep）。`TX_SERVICES` の種別 `runtimeOnly`（migrate URL なし、audit-admin は session の `audit-database` のまま）で `audit-tx-database` に向けた。実機（`DEV_PG_TX_POOLER=1 stack.sh up`）で Pod は `audit-tx-database`、`pg_stat_activity` の `audit` 接続のうち 2 本の接続元が tx Pooler Pod、audit-writer のログに error / prepared は 0 件（並列 CLI 負荷中）。テストは `TestTxPoolerRuntimeOnlyServicesGetNoMigrateURL`。**hydra も tx に展開（2026-11-07）**: hydra は上流ではなく `deploy/helm/hydra` の自前チャートで、マイグレーションは別 Job（`hydra migrate sql`、pre-install/upgrade hook）。チャートに `migrationJob.dsnSecretRef`（空なら `database.dsnSecretRef` と同じ）を足し、`TX_SERVICES` の種別 `hydraDsn` で配信 Pod を `hydra-tx-database`（key `url`）、Job を session の `hydra-database`（key `dsn`）にした（テストは `TestMigrationJobCanKeepASessionDSNWhileServingPodsUseAnother` と `TestTxPoolerHydraKeepsASessionDSNForItsMigrateJob`）。実機（`DEV_PG_TX_POOLER=1 stack.sh up`）で hydra-public / hydra-admin は `hydra-tx-database` で Running、`hydra` ロールの新規接続のうち配信側は tx Pooler Pod 経由（`commit`・`-- ping`）、migrate Job は session Pooler 経由。CLI の並列 Project 操作（6 並列×6 回、36 件）は全て成功し、hydra 2 Pod と tx Pooler 2 Pod のログに error / prepared / unrecognized は 0 件（DSN の `default_query_exec_mode=cache_describe` を Hydra が受け付けて起動した）。クライアント資格情報でのトークン発行の直接負荷は未実施（資格情報の取得が拒否されたため。CLI のリフレッシュと token hook 経由でのみ確認）。罠: Hydra の再起動で `stack.sh forward` の 4444 が旧 Pod を指したまま listen だけ残り `ready=000` になる。PID を指定して止め、forward を起動し直す。hydra の再デプロイ直後に、session Pooler 経由の hydra 接続が 6〜7 本残って見えたが、持ち主は migrate Job（session DSN）で、配信 Pod ではない（PgBouncer の `SHOW CLIENTS` で hydra のアクティブなクライアントは 0 件、サーバー接続は最後の使用〔14:06:40〕から `server_idle_timeout`〔600 秒〕後の 14:16:43 に 6 本から 0 本になった）。tx への展開の不具合ではなく、migrate Job が走った直後は idle 接続が約 10 分残るだけ。これで 4.2 の対象サービスは全て tx に展開済み（session のままは LISTEN・advisory lock を使う 4 つ）。**負荷下の確認（2026-11-07、`minerva-dev` のみ・wl2 停止、CLI 4 並列で Project の作成・一覧・削除）**: 成功は作成 32・一覧 58・削除 27。失敗は全て Traefik の `429 Too Many Requests`（principal 単位のレート制限。CLI の並列ではすぐ当たる）で、iam-admin / iam-authz / organization-admin / hydra-public のログと tx Pooler 2 Pod のログに prepared statement・SQLSTATE・接続枯渇のエラーは 0 件。ただし成功した操作が少なく、負荷としては弱い。レート制限を通らない直接の負荷（`scripts/loadtest-seed`）での再確認が残る。**直接負荷の確認（2026-11-08、iam-authz → tx Pooler）**: `loadtest-seed/iamauthz -principals 3000` で冷えたプリンシパルを入れ、`ghz` で `CheckPermission` を同時 50・3,000 件（port-forward 経由、Traefik を通さない）。3,000 件すべて OK、768 req/s、平均 65ms、p95 87ms、p99 258ms。実行中の iam-authz のログと tx Pooler 2 Pod のログに error / prepared / 接続枯渇は 0 件（Pooler のログは 46 行と 36 行で、取得できていることを確認）。`pg_stat_activity` の `iam` 接続は tx Pooler Pod の 2 つの IP から 5 本ずつ。冷えた経路のみで、長時間・高並列は未確認。**未確認**: routing の API（対象 Project でサービス未有効）。罠: イメージが MIGRATE 対応前だと環境変数が無視され、migrate が tx Pooler を通る。`redeploy.sh` を先に実行する。

- **読み取りレプリカ**: iam-authz の権限判定は replica に向けない（遅延で、RoleBinding を外した直後に古い権限が見える失効の遅れになるため）。`-ro` は遅延を許容できる一覧系の読み取りだけ。
- **DB の分離**: 今は分離しない。トリガは primary の CPU・書き込み TPS の実測。分離する順序の候補は書き込みの多い順に notification、hydra（トークン発行）、iam、metering。
- **notification の LISTEN**: Pooler を介さず primary の `-rw` に直接つなぐ専用接続にする。**実装済み（2026-11-07）**: `NOTIFICATION_ADMIN_LISTEN_DATABASE_URL`（チャートは `database.listenUrlSecretRef`、既定は空）を設定すると、Listener が 1 接続だけの専用プールで primary に直接つなぐ（通常プールは `DatabaseMaxConns` のまま）。未設定なら従来どおり通常プールを共有する。dev の配線は実装済み（`DEV_PG_POOLER=1` で `stack.sh` が `notification-listen-database` Secret〔`postgres-rw` 直結の DSN〕と `notification-admin` の `listenUrlSecretRef` overlay を作る。テストは `pooler_test.go`）。実機確認済み（2026-11-07、`DEV_PG_POOLER=1 stack.sh up` 後に `pg_stat_activity` で、LISTEN の接続元が admin Pod 自身＝primary 直結、通常クエリは Pooler Pod 経由と確認。通知の配信そのもの〔WatchNotifications〕は未確認→**確認済み（2026-11-07）**: `minerva notifications watch` を張った状態で、wl2 を含む Project に `builds trigger --existing-image docker.io/library/nginx:1.27` を流すと、約 45 秒後に `build.succeeded` を watch が受信した。このとき `pg_stat_activity` の `LISTEN notification_events` の接続元は notification-admin Pod 自身の IP（Pooler Pod ではない）で、DEV_PG_TX_POOLER=1 の構成のまま通った。`--existing-image` は許可レジストリの外（dev の zot 宛てなど）だと拒否される）。罠: イメージが LISTEN 専用接続の実装前だと環境変数が無視され、LISTEN が Pooler 経由になる。`redeploy.sh notification-admin` で再ビルドが要る。接続数は notification の Pod 数だけで小さいので、NATS への載せ替えは見送る。再検討のトリガは、Pod 数の増加で LISTEN 接続が `max_connections` の数 % を超えたとき。

通知の `LISTEN` のスケール（Broker / Listener / `pg_notify`）は Phase 5 の残課題として記録されている。接続を長く保持するので、Pooler の transaction モードと相性が悪い。専用の接続（Pooler を介さない）にするか、NATS に載せ替えるかを実測で決める。

### 4.3 Valkey / NATS（軸 B）

- **Valkey**（調査済み 2026-11-07）: クライアントは iam-authz と iam-admin だけ。用途は 2 つ。単一 Deployment・永続化なし・`allkeys-lru`・`maxmemory 256mb`。

| 用途 | キー | TTL | 欠けたとき |
|---|---|---|---|
| L2 実効権限キャッシュ（iam-authz が読み書き、iam-admin が削除） | `iam:effective_perms:{project}:{type}:{id}` | 1 時間（安全網。通常は変更時の明示削除） | `Get` のエラーは L3（Postgres）に落ちる、`Set` のエラーは無視。再起動・eviction は正しさに影響せず、L3 の負荷が増えるだけ |
| Device Authorization の状態（iam-admin のみ、唯一の保存先） | `iam:device_auth_{code,user_code,state}:*` | `ExpiresAt` まで | 実行中のログインが中断し、CLI のやり直しになる（再起動・eviction とも） |

  - **無効化の索引化（実装済み 2026-11-07）**: 以前は `SCAN iam:effective_perms:{project}:*` で全キー空間を走査しており、コストが Project 数 × principal 数に比例した。`Set` が `effective_perms_idx:{project}`（SET、TTL はエントリの 2 倍）にキーを記録し、`InvalidateProject` は `SMEMBERS`＋キーごとの `DEL`＋読んだ分だけの `SREM` で消す（走査なし。同時に入った `Set` の索引は残る）。`InvalidateAll` は `effective_perms_projects`（SET）の Project を順に無効化する。索引の無い古いエントリは TTL（1 時間）で消える。テストは `db/cache/effective_permissions_cache_test.go`（miniredis）。**実 Valkey での実測（2026-11-07、Docker 上の valkey 9-alpine〔`--save ""`、`maxmemory 256mb`、`allkeys-lru`〕、ホストから `InvalidateProject`、他 Project 50 件×10 エントリが同居）**: 1 Project のエントリ数 10 で 0.37ms、100 で 0.51ms、1,000 で 1.7ms、10,000 で 15ms で、エントリ数にほぼ比例（走査なし）。同居する他 Project の数には依存しない。単一ホストの値で、ネットワーク往復は含まない。
  - **正しさの注意**: 無効化の失敗（RoleBinding は commit 済み）はエラーで返るが、TTL が無いと古いエントリは自然には直らないため、安全網として既定 1 時間の TTL を足した（2026-11-07、`WithEffectivePermissionsTTL` で変更可、値は仮置き）。無効化失敗のリトライは実装済み（2026-11-08、`InvalidateProject` が倍々の待ちで既定 4 回まで再試行、`WithInvalidateRetry` で変更、待ちは ctx 取消で中断。Valkey の短い途切れでは古い権限が TTL まで残らない。テスト `…InvalidateProjectRetriesATransientValkeyFailure` など）。リトライを使い切ったときの失敗は従来どおり呼び出し元のエラーで返る。専用のアラートは未実装。
  - **eviction の混在**: 権限キャッシュと Device Authorization が同じ `allkeys-lru` で競合し、後者が期限前に消えうる。メモリ圧が出たら Device Authorization を別インスタンスか `volatile-lru`（TTL つきだけ対象）に分ける。
  - 水平化（replica を足す）は対象外。キャッシュとして単一で足りる間は `maxmemory` とキー数の監視だけ入れる。
- **NATS（Platform 用）**: 3 ノード。JetStream を使う用途の有無と、ストリームの置き場所を確認する。
- **nats-tenant（PubSub）**: 3 ノードのクラスタ 1 つに全テナントの Account を載せている。増やし方は「同じクラスタにノードを足す」と「テナントを複数クラスタへ分ける」の 2 つ。後者は Account → クラスタの対応表（Project → cluster_id と同型）が要る。当面は前者で足りるかを、Account 数 × Stream 数の実測で決める。

### 4.4 ClickHouse（軸 B）

- 1 シャード × 2 レプリカ。ピーク 500 件/s なら十分で、容量が先に問題になる。レプリカは増やせるが、リシャードはできない。そのため、**シャード数はデータ量の見積もり（保持期間 × 流量）で最初に決める**。現在は 1 でよいという結論に留め、再検討のトリガ（ディスク使用率、マージ遅延）を運用の指標に入れる。
- 古いデータは S3（アーカイブ、Phase 7 実装済み）へ逃がすので、ホットなデータ量は保持期間で決まる。

### 4.5 Storage / Registry（軸 C）

SeaweedFS（Platform のみ）はデータ面が 1 点に集中する。ワークロードクラスタが増えるほど、Database の WAL、イメージ push、log archive、Bucket の書き込みが Platform へ向かう。

- **volume**: レプリカを増やすだけで容量と帯域が増える（`volume.replicas` と `defaultReplication` を同時に上げる、チャートのコメントどおり）。
- **master**: 奇数台（3）の Raft に。
- **filer**: 現在 1 レプリカでメタデータはローカルストア。ここが単一障害点で、書き込みの上限にもなる。**決定（2026-11-07、公開情報の調査に基づく。wiki は 2019 年のスライド由来の記述が多い）**: 外部メタデータストアは Postgres にする（SeaweedFS が対応し、すでに CNPG で運用している部品）。メタデータの書き込みは S3 オブジェクトごとに発生するため、既存の Postgres と共有せず `postgres` チャートの別リリース（専用 CNPG クラスタ、4.2 の DB 分離と同じ考え方）にする。接続は PgBouncer 互換が未確認なので、最初は Pooler を介さず primary に直接つなぐ。外部化できれば filer / S3 ゲートウェイを複数にできる。**スパイク結果（2026-11-07、Docker 上の `weed server`＋postgres:18、filer.toml の `postgres2`、`s3put`。kind ではない単一ホストの相対比較）**: ①動く。ただし `name` 列に `COLLATE "C"` を付けないと S3 の list 順がバイト順にならない（filer が警告を出し遅い代替ソートに落ちる）ので、`createTable` で `name VARCHAR(65535) COLLATE "C"` にする。②テーブルは bucket ごとに作られる（`filemeta` と `.system` のほかに bucket 名のテーブル）。bucket 数が増えるとテーブル数も増えるため、規模での影響は未確認。③**性能は leveldb より低い（再測定は⑦）**: 64KiB PUT 同時 32 で 521 req/s（p50 22ms）対 2,280 req/s（p50 2ms）、4KiB PUT 同時 64 で 591 対 2,576 req/s。同時 1 では 132 対 481 req/s。GET は差が小さい。④**filer 2 台の読み取りの整合は確認**: filer 1 で書いた 300 件と 1,500 件を、filer 2 だけから全件読めた（逆向きも）。⑤**filer 2 台の同時書き込みは劣化しない（再測定で訂正）**: 初回の測定では 2 台同時で合計約 96 req/s と出たが、再現しなかった。同じ構成で再測定すると、2 台が同じ bucket に各 16 並列で書いて合計約 1,500 req/s（各 5,000 件を 2 回、各 700〜800 req/s）、別 bucket でも同じで、同じ bucket に 1 台だけ同時 32 で書いた約 1,365 req/s と変わらない。初回の劣化はホスト上の他コンテナ（leveldb 側の server を同時に起動していた）などの環境ノイズと見られ、原因は特定していない。⑥**`synchronous_commit=off` で約 1.7 倍**（単一 filer 同時 32 で 1,365 → 2,368 req/s、2 台同時の合計 約 1,500 → 約 2,960 req/s）。ただし直近のコミットを失いうるため、メタデータの損失は S3 オブジェクトの消失に直結する。CNPG の既定（on）のまま使い、変えるなら RPO を決めてから。⑦leveldb との差は同条件の再測定でも 1/4〜1/7（64KiB 同時 32: 1,187 / 579 対 4,981 / 3,455 req/s、4KiB 同時 64: 1,122 / 1,192 対 8,253 / 5,662 req/s。2 ラウンド、Docker 上の絶対値でばらつきが大きい）。**結論**: 外部化は機能し、filer 複数台の読み書きとも整合した。書き込みの上限は Postgres 側（ディスクと commit）で決まり、leveldb より低い。filer を複数にする動機は可用性、書き込み性能は Postgres のディスクで見る。残りは、CNPG の実ディスク上での測定と、`weed s3` 独立ゲートウェイとの組み合わせ。**チャート対応（2026-11-07）**: `filer.metadataStore.type=postgres` で `filer.toml`（ConfigMap、`postgres2`、`name` は `COLLATE "C"`、leveldb2 無効）をマウントし、パスワードは Secret から `WEED_POSTGRES2_PASSWORD` で渡す（host と `passwordSecretName` は必須、既定は空＝従来の leveldb。テストは `seaweedfs/chart_test.go`）。**実機確認（2026-11-07、kind に使い捨て namespace、Postgres 18 を 1 Pod〔sslmode=disable〕）**: 最初の起動は `filer.toml` の file 単位のマウントが失敗した（filer の rootfs が read-only で、`/etc/seaweedfs/filer.toml` のマウント先を作れず `not a directory`、S3 同居時は `/etc/seaweedfs` の Secret とも衝突）。ConfigMap と S3 の Secret を 1 つの projected volume（`filer-config`）にまとめて直し、Postgres 時のみこの形（既定の描画は従来のまま。テストで固定）。修正後は `configured filer store to postgres2`、`filemeta` / `.system` / bucket のテーブルが作られ、`name` 列は全て `COLLATE "C"`、並べ替えの警告は 0 件。S3 経由で 64KiB を 2,000 件 PUT/GET して全て成功（PUT 488 req/s、GET 2,968 req/s、同時 16、kind 上の単一ホストの値で性能の根拠にしない）、Postgres に 2,001 行。filer の Pod と PVC を消して空の PVC で作り直しても、同じオブジェクトが取得できた（メタデータが Postgres に残る）。未確認: CNPG の専用リリース、TLS（sslmode=require）、実ディスクでの測定。filer のレプリカ数は 1 のまま（複数台化と、s3 ゲートウェイの `-filer` を複数に向ける変更は未対応）。接続元の許可（外部 Postgres 側の NetworkPolicy）は利用者が設定する。
- **S3 ゲートウェイ**: `s3Gateway.enabled=true` で filer 同居をやめ、独立 Deployment（`weed s3 -filer=…`、HPA・PDB・topologySpread つき）にする（実装済み 2026-11-07、既定 off、テストは `seaweedfs/chart_test.go`）。実クラスタでの `weed s3` の `-iam.config`（STS）動作は未確認。filer は 1 レプリカのままなので、外部メタデータストア化までは filer が上限。
- **Storage の分離**: データ面の隔離や独立したスケールが要るときは、SeaweedFS を専用の Storage クラスタに置ける（既定は同居）。入り口は Storage クラスタ側の Traefik（サーバー TLS のみ、認証は SigV4/STS）、filer のバックアップは VolumeSnapshot、監視は Platform の Prometheus への federation。切り替えは共通値 `global.storage.internalS3Endpoint` と `StorageCell` の向き先の変更で足りる。総量そのものを増やすのは別の仕組み（複数セル、ADR-0148）。設計: [storage-cluster-separation-design.md](./../design/storage-cluster-separation-design.md)、実装の状況: [storage-cluster-separation-implementation-todo.md](../todo/storage-cluster-separation-implementation-todo.md)。
- **入口**: Traefik の `storage-s3-ingress`（レート制限・バッファリング無し）と、ワークロードクラスタ向けの公開 entryPoint（ADR-0097）を、クラスタごとの Hydra client ID 単位でレート制限する。
- **zot**: 現在は単一。複数にするには、キャッシュを Pod 外に出す必要がある。**決定（2026-11-07）**: 先に ADR-0097 の「各ワークロードクラスタに pull-through キャッシュを足す」を入れ（pull の帯域を Platform から外し、zot の構成は変えない）、zot 自体の複数化は、実測で push / pull が zot 単体で詰まった場合に限る。その場合の構成は公開ドキュメント（v2.1.0 以降の scale-out）のとおり、レプリカ＋共有 S3 バックエンド＋共有キャッシュ（Redis または DynamoDB）で、dedupe は切る（ストレージ使用量が増える）。**調査（2026-11-07、公式ドキュメント v2.1.11 の scale-out）**: ①レプリカは完全なステートレスではなく、リポジトリパスの SipHash で担当インスタンスが決まり、受けたインスタンスが担当へプロキシする（`cluster.members` の並びは全インスタンスで同一、共有 `hashKey`）。②障害時は自己修復せず、止まったインスタンス担当のリポジトリだけが影響を受け、非一時的な障害ではメンバーを外して再起動する（HA ではない）。③キャッシュはインスタンスにローカルを持たず全員が共有する（`remoteCache: true`、Redis の server・DB・keyprefix は全インスタンスで一致）。UI セッションを共有するには v2.1.9 以降の Redis `sessionDriver`。④ドキュメントに Valkey の記載は無い（Redis 互換だが未検証）。**結論**: 現行の Valkey（永続化なし・`allkeys-lru`）は流用しない。共有キャッシュはメタデータを保持するため eviction・再起動で失う構成にできず、永続化つきの専用インスタンスを別に立てる。**Valkey 互換の spike（2026-11-07、Docker 上の zot v2.1.21 を 2 台＋SeaweedFS S3＋Valkey 9、`cluster.members`／共有 `hashKey`）**: ①`remoteCache: true` と `cacheDriver.name: redis`（url は `redis://valkey:6379`）で Valkey に接続でき、dedupe 有効にするとキー `zot:blobs:original` と `zot:blobs:duplicates:<digest>` が書かれた。`remoteCache` を付けないと「ローカル DB を使う」警告だけで Valkey は使われない。dedupe 無効ではキーは 0 件（キャッシュは dedupe のためのもの）。②zot1 だけに push した 6 リポジトリを zot2 経由で manifest・blob とも全件取得できた（担当外はプロキシ、zot2 のログにプロキシ 72 行）。S3 に実体が 1 セット。③zot1 を止めると、zot1 担当のリポジトリ（7 件中 3 件）は取得失敗、zot2 担当の 4 件は成功。HA ではなく、止まった担当分だけが落ちる（公式ドキュメントどおり）。④Docker v2 manifest を push するには `http.compat: ["docker2s2"]` が要る（無いと 415）。⑤WSL2 のホストから docker network の IP には届かないので、spike のクライアントは同じ network のコンテナにする。**Valkey 停止・消失の確認（2026-11-07、5 章）**: 停止中は pull だけ通り push は全て失敗、消失すると dedupe された層が `BLOB_UNKNOWN`、`cacheDriver` を設定していると起動時に Valkey が必須。**結論**: 複数化では dedupe を切り、`cacheDriver`・`remoteCache` も設定しない（これで Valkey が不要になる）。`sessionDriver` は UI を有効にしていないので対象外。**未確認**: 負荷下の挙動、dedupe を有効にする場合の永続化つき Valkey の構成。
- **pull-through キャッシュの帯域（実測 2026-12-06、kind の 2 ノード）**: 上流（Platform の zot）が配るバイトは「イメージの種類数 × サイズ」で、ノード数・再 pull 回数に依存しない。2 ノード同時の初回 pull で上流は 1.0 倍（キャッシュなしは 2.0 倍）、キャッシュ済みの 2 台目は 0 バイト。満杯のあいだは 404 で上流へ落ちるため余計な帯域を使う。3 ノード以上での再測定は未了。設計は [zot-pull-through-cache-design.md](../design/zot-pull-through-cache-design.md) の 7 章。
- 上限が見えるまでは中央集約のまま、2 クラスタ分の書き込みで S3 / Traefik / filer を測る（Phase 3 に入れる）。

### 4.6 ワークロードクラスタ（軸 D）

- **分割**: ADR-0097 のとおり、1 クラスタ 50,000 単位で fill-first。クラスタを足すのは、Helm リリース（`releases-workload.tsv`）と `clusters` の登録だけで済むことを検証する（Phase 2〜3）。
- **各 controller**: orchestrator / build-controller / routing-controller は 1 クラスタあたり 1 リリース。**HA は `replicas: 2` を values で指定するだけ**（leader election は `replicas` > 1 で自動的に有効）。**実機確認済み（2026-11-07、kind の wl2 で orchestrator を `replicas=2`）**: Lease `orchestrator.paas.dev`（リリースの namespace）を 1 Pod が保持し、もう 1 Pod は Controller を起動せず待機した。leader の Pod を削除すると Lease が解放され（`ReleaseOnCancel`）、別 Pod が取得して `leaseTransitions` が 1 になった。**build-controller / routing-controller も同様に実機確認済み（2026-11-07、wl2 で `replicas=2`）**: Lease `build-controller.paas.dev` / `routing-controller.paas.dev` を 1 Pod が保持し、待機 Pod は Controller を起動せず、leader 削除後に別 Pod が取得して `leaseTransitions` が 1 になった（どちらも `redeploy.sh` で再ビルド後。再ビルド前の 11/1 ビルドのイメージは `LEADER_ELECT` を無視して 2 Pod とも Controller を起動した）。**storage-controller（Platform 側）も実機確認済み（2026-11-07、`replicas=2`）**: Lease `storage-controller.paas.dev` を 1 Pod が保持し、leader を削除すると別 Pod が取得して `leaseTransitions` が 2 になった。確認中に見つけた不具合: 待機 Pod は `crdmetrics.MetricsServer`（leader election 必須の Runnable）が起動せず、metrics ポートが閉じたまま TCP の liveness/readiness に落ちて再起動を繰り返した（rollout も完了しない）。`NeedLeaderElection() == false` を返すようにして解消（`pkg/crdmetrics`、テスト `TestMetricsServer_RunsWithoutLeaderElection`）。同じ型を使う orchestrator / build-controller / routing-controller も待機 Pod の `/metrics` が取れなかったので、共通で直る（再ビルドまでは旧イメージのまま）。罠: イメージが実装前（11/1 ビルド）のままだと `LEADER_ELECT=true` が無視され、2 Pod とも Controller を起動して Lease もできない（二重動作になる）。`redeploy.sh` での再ビルドが要る。
- **クラスタ内の観測**: Prometheus / VictoriaLogs / kube-state-metrics はクラスタごとにあり、時系列数は Application 数に比例する。ADR-0097 の 50,000 単位で保持できるか（メモリ・ディスク）は未計測。
- **etcd**: 実測 3.3KB/obj。20,000 件規模の負荷計測は範囲外としているが、**これが 1 クラスタの上限を決める**。

### 4.7 クラスタを跨ぐ集約（軸 D の裏返し）

クラスタが増えると、Platform 側で「全クラスタを回す」処理が O(クラスタ数) で遅くなる。

- 対象: database / function / workloadobs / build の使用量集約と List、metering の収集。
- 方針: ①クラスタごとの呼び出しを**上限付きの並列**で行う、②1 クラスタの遅延が全体を止めないよう**クラスタ単位のタイムアウト**を置く、③失敗は `PartialFailures` に載せて返す（metering は対応済み。他も揃っているか確認）、④全クラスタ集約を毎回しない読み取り（Project 単位）は、Project → cluster_id で 1 クラスタだけ引く。
- Project → cluster_id の引き当て（project-admin）は全サービスの共通経路になる。キャッシュと失効の仕組みを確認する。

## 5. 確認が必要な項目（実測・調査）

実測・調査のチェックリスト、残る課題の一覧（5.1）、データ面のベンチマーク計画（5.2）とその結果（5.3〜5.5）は [scalability-implementation-todo.md](../todo/scalability-implementation-todo.md) の 5 章に分けた。この文書には設計の決定だけを置く。

## 6. 実装の順序（案）

順序と各項目の進捗は [scalability-implementation-todo.md](../todo/scalability-implementation-todo.md) の 6 章を参照。


## 7. スコープ外

- 本番ノードのサイジング（CPU・メモリ・ディスクの具体値）。実測後に決める。
- 複数リージョン・DR。
