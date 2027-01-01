# PubSub Service 実装 TODOリスト

[pubsub-service-design.md](../design/pubsub-service-design.md)を実装可能な単位に分解したもの。各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位にしてある。**認可チェック（`CheckPermission`）を全RPCの先頭に置くテストを最初に書く。**

共通基盤（`buf generate`、`db/dbtest`、`pkg/authz`、`pkg/eventbus`）は既存のものを使う。

## 前提: 着手前に決めること

- [x] サービス構成・正本・写像・認証情報の方式（[ADR-0106](../adr/0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)、proposed）
- [x] ADR-0045・0046・0106を`accepted`にした（2026-10-12、スパイク16と本実装の結果を踏まえて）。署名鍵のローテーションは別ADRで扱う
- [x] user JWTの有効期間: 既定1時間・最大24時間で確定（2026-10-12）
- [x] Topic/Subscriptionの既定値・上限（保持7日・1GiB・1MiB／ack_wait 30秒・max_deliver 5）は`limits.go`の現状値で確定（2026-10-12。`max_bytes`の既定は2026-12-12に64MiBへ変更）

## Phase S: スパイク16（公開経路）

詳細は[application-execution-spike-plan.md](../spikes/application-execution-spike-plan.md)の16。**2026-10-12に実施済み**（TCP＋TLS-first＋PROXY protocol v2で成立、WebSocketは接続元IPが取れない、resolverの`limit`既定1,000件、revocationsは1件約94B）。ADR-0046のDecision 6の補足は反映済み（新ADRは不要と判断）。

- [x] (a) NATSクライアントがSNIを送り、Traefik `IngressRouteTCP`でSNIルーティングできる
- [x] (b) PROXY protocolで接続元IPを保持できる（TCP・WebSocket、nats-server#7924）
- [x] (c) Account数を増やしてAccount JWTサイズ・起動時間・メモリを測る
- [x] (d) `sync_interval`の適用単位（サーバー全体かストリーム単位か）の確認、Jepsen指摘（nats-server#7564）の修正状況の再確認

## Phase 0: proto・マイグレーション

- [x] `proto/paas/pubsub/v1/pubsub.proto`（`PubSubService`）。`buf lint`・`buf generate`
- [x] `pubsub_accounts`/`pubsub_topics`/`pubsub_subscriptions`/`pubsub_credential_revocations`のマイグレーションと部分一意インデックス
- [x] `db/pubsubrepo`と`db/dbtest`による統合テスト

## Phase 1: NATS Account・JWT層（`pkg/natsaccount`、NATS不要の純関数＋インメモリnats-server）

**完了（2026-10-12、カバレッジ86.5%）**。実装で分かったこと:
- **ACK応答subjectはv1が既定**（`$JS.ACK.<stream>.<consumer>.…`）。v2（`$JS.ACK.<domain>.<hash>.<stream>.<consumer>.…`）はnats-serverのfeature flag `js_ack_fc_v2`有効時のみ。SUBSCRIBERは両方を許可している。結合テストで検出（v2だけだとackがタイムアウトする）
- jwt/v2の`Encode`は`iat`を壁時計で上書きする。`IssueUserJWT`の`now`はexpにだけ効く。revocationの比較は`iat <= revoked_at`（同一秒は失効扱い）
- Account本体の秘密鍵は保存せず、signing keyのseedだけをSecret（`sk-<小文字の公開鍵>`）に置く
- 設計書にあった「DLQ advisoryのexport」は入れていない（同一Account内のadvisoryは自分のAccountで購読できる。exportはAccount間共有のための仕組み）
- 決定（2026-10-12）: user JWTの`proxy_required`は使わない。nats-server v2.15.0では、`proxies { trusted }`に登録した鍵でプロキシ自身が接続のnonceに署名していることを要求する機構で、PROXY protocol v2とは別物。Traefikはnonceに署名できず、付けるとTraefik経由の接続も全て拒否される。NATS Podへの直接接続の抑止は、Tenant NATSのNetworkPolicy（Traefikからの接続のみ許可）で行う

- [x] Topic名・Subscription名の検証（subject注入のテーブルテスト）
- [x] 権限テンプレート（`PUBLISHER`/`SUBSCRIBER`）の純関数。越境しないことをテーブルテストで固定
- [x] `Signer`インターフェースとK8s Secret実装（オペレーター鍵・Account signing key）
- [x] Account JWT / user JWT生成（`nats-io/jwt/v2`、`nkeys`）。有効期限・revocations
- [x] 埋め込みnats-server（operator mode、resolver）に対する結合テスト: 発行したuser JWTでpublish/consumeでき、他Topicは拒否される

## Phase 2: 収束ループ

`services/pubsub`（`Converger`、`Backend`/`NATSBackend`）。行は`LeaseDue`（`SKIP LOCKED`＋リース）で取り、Account→Topic→Subscriptionの順に1バッチずつ収束させる。2026-10-12に実装、`-race`・結合テスト（Postgres＋埋め込みnats-server、operator mode、`DirAccResolver`）でGREEN、カバレッジ85.7%。

- [x] Account JWTのpush、Stream・Consumerの作成・更新・削除（冪等）
- [x] ドリフト検出（NATS側の手動変更・欠落を直す）: 専用の検出器は作らず、ACTIVE行も`Resync`（既定5分）ごとに`Ensure`し直す（`CreateOrUpdate`が欠落・書き換えを直す）。ドリフト件数のメトリクスはPhase 4で、`Ensure`が「変更したか」を返す形にして足す
- [x] 失敗のバックオフと状態（`PENDING`→`ACTIVE`、`DELETING`→`DELETED`）: 連続失敗数に応じた指数バックオフ（5秒〜5分）、`failure_reason`保存
- [x] 複数レプリカで二重適用しない（`SKIP LOCKED`）
- [x] 持ち越し（Phase 3で完了）: Account削除、`LimitsProvider`を`project_quotas`に接続（現状は`StaticLimits`）、収束ループの`cmd/pubsub-admin`への組み込み（`Converger.Run`）
- [x] 性能計測と並列化（2026-10-12）: 逐次処理は模擬クラスタ（往復5ms）で約165行/s止まりだったため、バッチ内を並列に収束させる（`Concurrency`、既定8、約5.9倍）。`IssueCredentials`と`LeaseDue`は問題なし。実3ノードクラスタでの再計測は未実施
- 知見: full resolverは別オペレーターが署名したAccount JWTも`$SYS.REQ.CLAIMS.UPDATE`で受理する（使用時に拒否される）。pushを受ける側の検証には頼らず、自サービスが署名したJWTだけをpushする

## Phase 3: gRPCサービスと認可

2026-10-12に着手（5af5b78/0047c22/e851825）。実装で決めたこと:
- 権限キーは設計の`pubsub.topic.*`/`pubsub.subscription.*`/`pubsub.credentials.issue-publisher|issue-subscriber|revoke`（2026-11-09に`issue`を種類別に分割。`pubsub.subscriber`で発行できるのはSUBSCRIBERのみ、`pubsub.publisher`ロールを新設）に加え、`GetUsage`用に`pubsub.usage.get`を追加（reader tier）。書き込み系はwriter tier（`IssueCredentials`も書き込み扱い）
- クォータは`project_quotas`の予約ではなく、**作成時に生きている行数（`CountLive`）と`QuotaProvider`の上限を比較**する方式にした。並行作成で1件超過しうるが、Accountの`max_streams`/`max_consumers`（同じクォータから導く）がNATS側の最終防壁になる。`project_quotas`への接続（`QuotaProvider`の実装）は未了
- Topic/Subscriptionの既定値・上限（`limits.go`）は確定値（保持7日・64MiB・1MiB／ack_wait 30秒・max_deliver 5）
- Accountは最初の`CreateTopic`で遅延作成。競合で負けた側は自分の署名鍵を捨てる

- [x] 全RPCの`CheckPermission`ガード（RED第一テスト: 認可拒否）。`Server`＋`Ops`インターフェース（`connect_server.go`/`ops.go`/`permissions.go`）
- [x] Topic/Subscription CRUD、ページング、クォータ（行数比較）、`IssueCredentials`/`RevokeCredentials`/`GetUsage`のサービス層（`service.go`/`credentials.go`、実Postgres＋実`KeySigner`でテスト）
- [x] `ServiceOperatorService`（`OPT_IN`、`handles_project_deletion`、`DescribeCatalog`）。`OnProjectDeleted`は`ProjectPurger`に委譲（`service_operator_server.go`）
- [x] `ProjectPurger`の実装（`Service.PurgeProject`、`purge.go`）: 全Topicを`DELETING`にし、Converger側でTopic・Subscriptionが全て消えてからAccountを`DELETING`→resolverから削除→署名鍵削除→`DELETED`の順に進める。各段が再実行可能（署名鍵はクラスタがAccountを落とした後にだけ消す）。`Signer.SignDeleteRequest`・`NATSBackend.DeleteAccount`（`$SYS.REQ.CLAIMS.DELETE`）・`AccountRepository.MarkDeleting/MarkDeleted`を追加。**Tenant NATSのresolverは`allow_delete`（`RenameDeleted`相当）が必須**で、`deploy/helm/nats-tenant/`とローカルdevのnats confに入れる（Phase 6）
- [x] `UsageSource`のNATS実装（`NATSBackend.Usage`、`nats_usage.go`）: 保持メッセージ数・バイト数はAccountのStream状態の合計、接続数は`$SYS.REQ.ACCOUNT.PING.STATZ`の全サーバー応答の合計（最初の応答を最大2秒、以降は250msの無音で打ち切り）
- [x] `QuotaProvider`/`LimitsProvider`は全Project共通の静的値で確定（2026-10-12、下の決定参照）
- [x] `cmd/pubsub-admin`（config、main、`Converger.Run`、tenant/internalの2リスナー、`pkg/authz`・`SecretKeyStore`（K8s Secret）・`NATSBackend`の配線）。クォータ/Account上限は暫定で`StaticQuota`/`StaticLimits`（env `PUBSUB_ADMIN_MAX_TOPICS`/`MAX_SUBSCRIPTIONS`、Account上限はそこから導出）。Traefikのrouterは未（Phase 6）
- 決定（2026-10-12）: 上限は全Project共通の静的値（env）のまま確定し、`project_quotas`には接続しない（容量予約でTopic数上限とは性質が違う）。per-Projectの設定テーブルは、プラン・課金など上限を変える要件が出るまで作らない（YAGNI）。そのときは`QuotaProvider`/`LimitsProvider`の実装差し替えで対応する
- 備考: IAMへの権限カタログ登録はコンパイル時のseedではなく、デプロイ時に`minerva-operator`のtrusted-system-service登録（`--operator-endpoint`）で`DescribeCatalog`を取り込む方式（ADR-0029）。`cmd/iam-admin`のseedへ足す作業は不要。`AllPermissionKeys`のコメントにあるseed言及は他サービス（routing等）も同様に古い

## Phase 4: Operator・横断的関心事

- [x] `PubSubPlatformAdminService`（`ListAllAccounts`/`SuspendAccount`/`ResumeAccount`、`platform_server.go`/`platform_service.go`、`cmd/pubsub-admin`の内部リスナーに搭載）。遮断は`pubsub_accounts.suspended_at`を立てて`jwt_version`を上げ、Convergerが接続上限0のAccount JWTをpushして全接続を落とす（Streamと保持メッセージは残る）。`IssueCredentials`は`ErrSuspended`（PermissionDenied）で拒否。cross-projectの一覧はAccount単位（Topic単位の横断一覧は未実装）。監査/通知は下の項目で配線
- [x] 監査ログのrecorder配線（`audit.go`、`WithAuditRecorder`/`WithPlatformAudit`、`cmd/pubsub-admin/audit.go`）。成功したTopic/Subscription作成・削除、認証情報の発行・失効（user JWT本体は記録しない）、Account遮断・解除（遮断理由つき、対象Projectに記録）。env `PUBSUB_ADMIN_AUDIT_WRITER_ADDR`（既定は無効）・`PUBSUB_ADMIN_AUDIT_SOURCE_SERVICE`（既定`pubsub`）・`PUBSUB_ADMIN_HYDRA_*`。audit-writerへの`pubsub`サービス登録は運用側で必要
- [x] 通知のrecorder配線（`notification.go`、`WithPlatformNotifications`、`cmd/pubsub-admin/notification.go`）。Account遮断（`account.suspended`、warning）・解除（`account.resumed`、info）を対象Projectへ通知。遮断理由はペイロードに含めず監査ログのみ。env `PUBSUB_ADMIN_NOTIFICATION_WORKER_ADDR`（既定は無効）・`PUBSUB_ADMIN_NOTIFICATION_SOURCE_SERVICE`（既定`pubsub`）。notification-workerへの`pubsub`サービス登録は運用側で必要。クォータ到達の通知は要否未定のため未着手
- [x] メトリクス（収束）: `Converger`が行ごとに`minerva.pubsub.convergences`（kind×result）と`minerva.pubsub.convergence.duration`（kind）を出す（`metrics.go`/`otel_metrics.go`、`cmd/pubsub-admin`で配線）。シャットダウン起因の失敗は数えない
- [x] メトリクス（ドリフト）: `Backend.EnsureStream/EnsureConsumer`が「作成・更新したか」を返し、`Converger`がACTIVEな行で変更があったときだけ`minerva.pubsub.drift`（kind: topic/subscription）を加算する。PENDINGの初回作成は数えない
- [x] メトリクス（state別ゲージ）: `minerva.pubsub.rows`（kind×state、DELETEDは除く）。各リポジトリの`CountByState`を収集時にPostgresから読む（`RegisterStateGauge`）。行が無いstateは出ないので0として読む
- [x] メトリクス（容量）: `minerva.pubsub.nats.storage.reserved_ratio`（server別）。`$SYS.REQ.SERVER.PING.JSZ` の `reserved_storage / config.max_storage` を収集時に読む（`NATSBackend.StorageCapacity`、`RegisterCapacityGauge`）。クラスタでは Stream の `MaxBytes` 合計が各サーバーの予約として効き、満杯だと新しい Topic が `insufficient storage` で失敗するため（docs/architecture/scalability-design.md 5 章、2026-11-08）
- 決定（2026-10-12）: Account別使用量のメトリクスは作らない（`NATSBackend.Usage`をProject単位で回すと収集コストがProject数に比例して増える）。使用量は`GetUsage`のオンデマンド取得のみ。収束・ドリフト・state別ゲージで運用上は足りる
- [x] e2e（`e2e/pubsub_lifecycle_test.go`）: 実Postgres＋埋め込みTenant NATS（operatorモード、`allow_delete`）で、Topic/Subscription作成→Converger収束→発行した認証情報でpublish/consume→`PurgeProject`でAccount削除→同じ認証情報で接続不可、まで。IAM/Hydra経由の認可（Traefik・`pkg/authz`）は通さず`Service`直呼び

## Phase 5: クライアント層

- [x] `sdk/go/pubsub`（`paas.Client.PubSub`）。Topic/Subscriptionの一覧は`internal/paging`で遅延反復
- [x] `cli/pkg/pubsub`（`minerva pubsub topics|subscriptions|credentials|usage`）。`credentials issue`は`--public-key`省略時にNKeyペアをローカル生成し、NATS `.creds`ファイル（JWT＋seed、`--out`時は0600）を出力する。seedはサーバーへ送らない。確認プロンプトは他サービスと同じ（非TTYでは確認なし）
- [x] MCP annotation（protoに既存）、docs-portal自動反映（`make docs`）
- 決定（2026-10-12）: 接続ヘルパ（`IssueCredentials`の結果でNATSへ接続するSDK側のラッパ）はsdk/goに入れない。`nats.go`は依存が重く価値が薄い。CLIの`.creds`出力でnatsクライアントは直接使える
- [x] Web Console（`web/console/src/features/pubsub`、`/pubsub`。Topic/Subscriptionの一覧・作成・削除（削除は確認つき、DELETING/DELETEDは無効化）とProject使用量の表示。全ページを辿る。認証情報の発行はNKey鍵ペアをブラウザで作る必要があるためCLI（`minerva pubsub credentials issue`）に任せ、Consoleには入れない。`pubsub-page.test.tsx`でGREEN）
- [x] メッセージ確認（[ADR-0115](../adr/0115-pubsub-console-message-check-via-publish-and-peek-rpcs.md)、2026-10-17）。`PublishMessage`/`PeekMessages` RPC（`pubsub.message.publish`/`pubsub.message.peek`、writer tier、publishのみ監査）、`services/pubsub/messages*.go`・`nats_messages.go`（ordered consumerで消費せず読む。Subscription指定時はack位置の次から）、Web Consoleの`message-inspector.tsx`（TopicごとにMessagesボタン→送信フォームと未処理分の一覧）。埋め込みNATSの実テストとConnect/サービス層でGREEN。`sdk/go/pubsub`の`PublishMessage`/`PeekMessages`と`minerva pubsub messages publish|peek`（`--data`/`--file`/`--header`、peekは`--subscription`/`--from`/`--limit`）もGREEN。**未実施**: `seed-iam-permissions`再実行後のConsole実機確認（再実行しないと403になる）

## Phase 6: 配備・開発環境

- [x] ローカルdev: `make dev-up FEATURES=pubsub`（`scripts/pubsub-dev-nats`がoperator鍵をdevクラスタのSecretに作り、`tmp/nats-tenant/`にoperator modeのconf・operator JWT・system `.creds`を書く。composeの`pubsub` profileの`nats-tenant`が`:4223`で起動）、`make dev FEATURES=pubsub`（Procfile/`.air/pubsub-admin.toml`、opt-in）、Postgres初期化SQL（006）、ローカルTraefikのテナント・ServiceOperator・Platformルーター、`dev-bootstrap.sh`のServiceAccount登録（`:8114`）。生成したconfで実際のnats-serverが起動しsystem credsで`$SYS.REQ.ACCOUNT.PING.STATZ`に応答が返ることまで確認。`pubsub-admin`をdevクラスタ込みで通しで動かす検証は未実施（KUBECONFIGが要る）
- [x] Helm chart `deploy/helm/pubsub-admin`（routing-adminと同形。Deployment/Service/SA、署名鍵Secret用の名前空間限定Role（get/create/deleteのみ）、system credsはSecretを読み取り専用マウント。audit/notification有効時のみHydra資格情報を必須化。`chart_test.go`でGREEN）と`deploy/helm/nats-tenant`（StatefulSet 3レプリカ、operatorモード・full resolver・`allow_delete`・`sync_interval: always`、既存Secret `auth.conf`/`operator.jwt`をinclude、任意のクライアントTLS。`chart_test.go`でGREEN）。**実クラスタ検証済み（2026-10-12、kind `minerva-dev`、Cilium）**: 実クラスタで2件の不具合を発見・修正した（nats-serverは`include`の絶対パスを設定ファイルのディレクトリに結合するため`include "../nats-auth/auth.conf"`の相対パスに、Serviceのポート名`service-operator`は16文字で上限15文字を超えるため`svc-operator`に）。nats-tenant 3レプリカがReady・JetStreamメタリーダー選出、pubsub-admin 2レプリカがReady。Topic/Subscriptionの収束→資格情報発行→publish/consume→Purge→資格情報の失効を実Pod上のConvergerで通した。`/var/run/minerva`のhostPathはiam-nodeagent未導入のkindでは手で作る必要がある。application-admin/config-admin/build-admin/routing-adminのチャートにも同じ`service-operator`ポート名がある（未対応）。**未検証**: IAM経由の認可を含むAPI（Traefik越し）
- [x] 本番Traefik router（`routers.yml`のPubSubService、`service-operator-routers.yml`のHost router、`pubsub-platform-routers.yml`、Traefik chartの`operatorServices`に`pubsub`。`pubsub_routers_test.go`で本番・local両方をGREEN）。同時にlocal/routers.ymlで`pubsub-admin`のservice定義が欠けていた不具合を修正
- [x] 本番のTenant NATSブートストラップ: `scripts/pubsub-dev-nats -production`（`prod.go`）がnats-tenant chartの`authSecretName`用Secret（`auth.conf`=operator/system_account/resolver_preload、`operator.jwt`）とpubsub-adminの`systemCredsSecretRef`用Secret（`sys.creds`）を作る。auth Secretを最後に書く完了マーカーとし、既存なら何もしない（system鍵はどこにも残らないため再生成不可）、中断時はcreds Secretを作り直す。fakeクライアントでテスト。**実クラスタで実行済み（2026-10-12）**: `-production`で4つのSecretが作られ、nats-tenant・pubsub-adminがそれを使って起動した
- [x] ServiceAccount登録（trusted-system-service）: 人間のOperatorが行う運用手順のためコード変更は無く、`docs/guides/RUNBOOK.md`のPubSub Service (operations)に手順を追記。ローカルdevは`dev-bootstrap.sh`が実施済み
- [x] RUNBOOK（`docs/guides/RUNBOOK.md`のPubSub Service (operations)。Tenantクラスタ障害・Account遮断・削除滞留）
- [x] `deploy/helm/nats-tenant`にNetworkPolicy（`templates/networkpolicy.yaml`。クライアントポート4222は`networkPolicy.clientFrom`（Traefik）と`adminFrom`（既定は同namespaceのpubsub-adminのPod）のみ、クラスタ内ルート6222とmonitor 8222はTenant NATS同士と`adminFrom`のみ。`clientFrom`が空ならクライアントは誰も繋げない。`chart_test.go`でGREEN）。`proxy_required`を使わない代わりの直接接続抑止（2026-10-12決定）。kubeletのprobe（8222）はCilium下でも通ることを実クラスタで確認した（3レプリカともReady）。同一クラスタで、Traefik名前空間からは4222のみ開き、それ以外の名前空間からは4222/6222/8222すべて閉じることも確認した
- [x] オペレーター署名鍵のローテーション（[ADR-0107](../adr/0107-nats-operator-signing-key-rotation-via-operator-signing-keys.md)、accepted）: 鍵をID鍵（信頼点、`pubsub-admin`は読まない）と署名鍵（operator JWTの`signing_keys`、Account JWT・削除要求の署名）に分けた。`pubsub_accounts.signed_by`（最後のpushの署名鍵）を`Converger`が記録し、`pubsub-dev-nats -production -rotate-signing-key/-retire-signing-key`がoperator JWTを更新する。手順はRUNBOOK。埋め込みnats-serverで署名鍵署名のAccount JWT push・削除が受理されることを確認済み。実クラスタでnats-tenantのローリング再起動を挟んだ通しを確認済み（2026-10-12）: 新鍵追加→再起動→`PUBSUB_ADMIN_OPERATOR_KEY_REF`切替→Resync（5分）後に`signed_by`が新鍵へ→旧鍵失効→再起動の後も新規Projectの通しがPASS。失効後に旧鍵で署名した削除要求は`not trusted`で拒否された。Account自身の署名鍵（user JWT用）のローテーションは対象外
- [x] 実環境確認で2件修正（2026-10-14、Functionのトリガー確認の過程）: (1) `ListTopics`/`ListSubscriptions`が`page_size`未指定（0）で`LIMIT 0`となり常に空を返していた（`apipage.Clamp`、既定50・最大200）。(2) `PUBSUB_ADMIN_NATS_REPLICAS`を追加（未設定は3）。単一ノードのローカルTenant NATSは`replicas > 1`のStreamを拒否するため、`.env.example`では1にしてある
