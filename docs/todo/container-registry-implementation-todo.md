# Container Registry 実装 TODOリスト

[container-registry-design.md](../design/container-registry-design.md)を実装可能な単位に分解したもの。各フェーズがそれ自体でRED→GREEN→REFACTORを回せる単位にしてある。**2026-09-29時点で設計のみ完了。2026-10-01にPhase 1（トークン認証エンドポイントとスキャフォールド）を実装、Phase 0（実zotでの検証）は2026-10-01に実施済み（結果は[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)末尾。htpasswdとbearerは併用不可、`dedupe`は無効、zot admin資格情報は不要）**。もとは[application-execution-implementation-todo.md](./application-execution-implementation-todo.md)のPhase 5a〜5cだったものを、レジストリがApplication実行基盤から独立したため（[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)、[ADR-0062](../adr/0062-self-hosted-container-registry-zot-on-storage-service.md) Decision 2・3を置き換え）別文書に分離した。

Container RegistryはApplication・Build・Release・Environmentに依存しない。**依存するのはStorage Service（blobバックエンドの内部システムバケット）だけ**で、[storage-service-implementation-todo.md](./storage-service-implementation-todo.md) Phase 1〜2（バケット作成とSeaweedFS配置）の完了が前提になる。Build実行からのpush連携（`build-controller`側）は、レジストリを使う側の作業としてApplication実行基盤のTODOに置く（[application-execution-implementation-todo.md](./application-execution-implementation-todo.md) Phase 3の「Container Registry連携」）。

## 前提: 着手前に決めるべきこと

- [x] コンテナレジストリ: 自前ホストのzot、blobバックエンドはStorage Service（[ADR-0062](../adr/0062-self-hosted-container-registry-zot-on-storage-service.md) Decision 1）
- [x] **独立性・認証方式**: Projectスコープの汎用サービスとし、IAM連携のbearerトークン認証でユーザーに直接公開する。`Repository` CRDは作らない（ADR-0073）
- [x] **サービス有効化（[ADR-0030](../adr/0030-project-service-enablement.md)）の適用**: `OPT_IN`のワークロード機能とする（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)、2026-09-29に「常時有効」から変更）。`DescribeCatalog`で`enablement=OPT_IN`・`depends_on`空・`handles_project_deletion=true`を申告する実装は、Phase 1の`ServiceOperatorService`実装で行う（[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）
- [x] **zotの設定互換性の検証**（ADR-0073 Risks）: 2026-10-01に実施。ADR-0073を修正済み

## Phase 0: zotの検証（PoC）と配置

前提: [storage-service-implementation-todo.md](./storage-service-implementation-todo.md) Phase 1〜2（Storage Service、blobバックエンド）完了。

- [x] **実装前の検証（ADR-0073 Risks）**（2026-10-01実施、ADR-0073に結果を記載）: zotのbearer認証とhtpasswdの併用、bearerトークンの`access`クレームから`accessControl`へのマッピング、S3バックエンドでのblob重複排除がローカルのキャッシュDB（BoltDB等）を要するか（ADR-0062の「専用PVCなし」と両立するか）を、実際のzotで確認する。結果次第でADR-0073を修正する
- [x] `deploy/zot/`（2026-10-01、`zot.yaml`と`zot_manifest_test.go`。**実クラスタへの適用は未実施**、イメージはPhase 0で検証したv2.1.21。バケット名`sys-registry-blobs`・`regionendpoint`・`realm`/`service`はプレースホルダで環境ごとに置換。S3資格情報・署名用証明書はSecret`zot-s3`/`zot-token-cert`で別途作成。registry-adminが起動時にバケットを作る配線は次項で未着手）: zotのDeploymentマニフェスト（S3互換storage driverでStorage Serviceの内部システムバケットを指す。テナントのBucketとは別）、bearer認証（`realm`/`service`/`cert`）、`dedupe: false`、`rootDirectory`は`emptyDir`、匿名アクセス禁止（htpasswdは併用不可のため置かない）
- [x] レジストリ用の内部システムバケットを、registry側が起動時に`StoragePlatformAdminService.EnsureSystemBucket`で作り、`GetSystemBucketCredentials`で資格情報を得る（2026-10-01実装: `services/registry/system_bucket.go`の`BucketEnsurer`が`purpose=blobs`・バージョニングなしで`sys-registry-blobs`を冪等に作る。`REGISTRY_ADMIN_STORAGE_PLATFORM_ADMIN_ADDR`設定時のみ有効で、Hydraクライアント変数が必須。起動はStorage停止でも止めず、バックグラウンドで成功までリトライ（ADR-0092 Decision 9）。`GetSystemBucketCredentials`の利用は2026-10-02に完了（zotのS3資格情報はloopback資格情報サイドカー`cmd/registry-s3-credentials`が供給し、Secret`zot-s3`は廃止。[ADR-0093](../adr/0093-zot-s3-credentials-via-loopback-credential-sidecar.md)はaccepted。実Storageでの動作確認は下のPhase 0b参照）（[ADR-0092](../adr/0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)。Storage側はレジストリを知らない。Storage側の実装は[storage-service-implementation-todo.md](./storage-service-implementation-todo.md) Phase 2）

### Phase 0b: zotのS3資格情報サイドカー（[ADR-0093](../adr/0093-zot-s3-credentials-via-loopback-credential-sidecar.md)、proposed）

前提: Phase 0の`EnsureSystemBucket`配線（上記）完了。Storage側の`GetSystemBucketCredentials`（[storage-service-implementation-todo.md](./storage-service-implementation-todo.md) Phase 2）が実装済みであること。2026-10-02にサイドカー本体・zot.yaml更新まで実装済み（未了はイメージビルド・開発環境・RUNBOOK・実クラスタ結合確認）。ADR-0093のRisksにある2件の実機検証（下記先頭項目）が通るまで、ADRはproposedのまま維持する。

- [x] **先行検証（ADR-0093 Risks）**（2026-10-01実施、結果はADR-0093のRisksに記載。ADRのStatusは、実装版サイドカーでの結合確認まで`proposed`のまま）: 実zot v2.1.21＋実SeaweedFS STSで、`accesskey`省略＋`AWS_CONTAINER_CREDENTIALS_FULL_URI`のデフォルトチェーンが使われること、`Token`付き署名のS3リクエストをSeaweedFSが受け付けること、1時間の有効期間をまたいでblobの読み書きが続くことを確認する。結果をADR-0093に反映し、通ればacceptedへ
- [x] `cmd/registry-s3-credentials`の資格情報キャッシュ（TDD、fakeの`GetSystemBucketCredentials`）: `purpose=blobs`・`accesses=[read, write, delete]`で取得し、期限の手前まで保持してリクエストごとにStorageを呼ばない。ECS形式JSON（`AccessKeyId`/`SecretAccessKey`/`Token`/`Expiration`）で返す。Storage到達不能でも保持分が有効な間はそれを返し、期限切れかつ取得失敗なら`503`（Decision 2・5）（2026-10-02: `services/registry/s3_credentials.go`の`S3CredentialSource`。更新はSDKの再取得窓（期限5分前）の外側で止まるよう期限10分前に行い、Storage呼び出しは10秒でタイムアウト）
- [x] loopback待ち受けのHTTPサーバー（TDD）: `127.0.0.1`のみで`/credentials`を提供し、loopback以外のバインド設定を拒否する。`AWS_CONTAINER_AUTHORIZATION_TOKEN`は使わない（Decision 4）（2026-10-02: `config.go`が、リテラルのloopback IP以外の`REGISTRY_S3_CREDENTIALS_LISTEN_ADDR`を起動時に拒否。既定`127.0.0.1:8080`）
- [x] `cmd/registry-s3-credentials`の`main.go`/`config.go`: registry-adminと同じtrusted system service（Hydra Client Credentials、`service_name=registry`）で`StoragePlatformAdminService`を呼ぶ。`EnsureSystemBucket`は呼ばない（Decision 3・6）。必須設定の欠落は起動時に失敗させる（2026-10-02。obs/OTelは未配線）
- [x] 起動時の初回取得成功を返すstartup probe用エンドポイント（Decision 5）（2026-10-02: kubeletのhttpGetはloopbackに届かないため、`registry-s3-credentials probe`サブコマンドのexec probeにした）
- [x] `deploy/zot/zot.yaml`の更新（`zot_manifest_test.go`を先に更新）: サイドカーをnative sidecar（`initContainers`＋`restartPolicy: Always`）として追加、zotに`AWS_CONTAINER_CREDENTIALS_FULL_URI=http://127.0.0.1:<port>/credentials`を設定、`accesskey`/`secretkey`の設定とSecret`zot-s3`を廃止、registry-adminと同じHydra Client SecretをサイドカーへマウントするSecret参照を追加。コンテナがzotとサイドカーの2つだけであることをテストで固定する（2026-10-02: Secret名は`registry-hydra-client`（`client-id`/`client-secret`）。イメージタグ・Storage/HydraのURLはプレースホルダ）
- [x] サイドカーのイメージビルド（Dockerfile・Makefileターゲット）（2026-10-02: `cmd/registry-s3-credentials/Dockerfile`＋`make image-registry-s3-credentials`。scratchイメージ）
- [x] 開発環境（`scripts/dev-bootstrap.sh`/kind）の対応: native sidecarはK8s 1.29以上が前提のため、開発クラスタのバージョンを確認する。STSを使えない開発環境では静的キー（Secret`zot-s3`）を代替として残す方針（ADR-0093 Alternative 1）を、手順に明記する（2026-10-02: 開発クラスタは`deploy/dev/cluster/versions.env`の`kindest/node:v1.37.0`で要件を満たす。`dev-bootstrap.sh`はzotを適用しないため変更なし。静的キーの代替手順はRUNBOOKに記載）
- [x] [RUNBOOK](../guides/RUNBOOK.md)「Container Registry」の更新（2026-10-02: 「zot's S3 credentials」節を追加。`zot-s3`は元々RUNBOOKに無かったため置換でなく新設）: `zot-s3`Secretの作成手順をサイドカー方式に置き換え、Hydra Client Secretのローテーション時にregistry-adminとサイドカーの両Podを更新する手順を追記する
- [x] 実クラスタでの結合確認（2026-10-02完了。確認済み: 取得・push/pull・Storage停止中の保持分利用・停止中のPod再作成でInit待機・復旧で自動起動・期限10分前の自動更新・旧期限後のpush/pull・zotのGCでのblob削除・Storage停止中に期限切れ→`503`/zotは404・Podの再起動なしで約20秒復旧・期限をまたぐ大blobは**Storage停止中のみ**失敗（500）。結果はADR-0093「実装版の結合確認」）
- [x] 完了後、Phase 0の`GetSystemBucketCredentials`項目の「**未完了**」注記と、`deploy/zot/zot.yaml`の暫定方式の記述を更新する（2026-10-02: Phase 0項目の注記を更新。`zot.yaml`は既にサイドカー方式で暫定方式の記述は残っていない。ADR-0093はaccepted）

## Phase 1: `registry-admin`（トークン認証エンドポイント）

前提: Phase 0完了。

- [x] `services/registry/`・`cmd/registry-admin/`のスキャフォールド。権限キー`registry.repositories.read`/`write`/`delete`を`PermissionSpecs`/`AllPermissionKeys`に定義し、`ServiceOperatorService.DescribeCatalog`経由でIAMのcatalogへ流す（ADR-0029）。事前定義ロール`registry.repositories.publisher`（`registry.repositories.write`のみ）を`PredefinedRoleSpecs`に追加（TDD）。`DescribeCatalog`は`enablement=OPT_IN`・`depends_on`空を申告。`handles_project_deletion`はPhase 2の`OnProjectDeleted`実装と同時に`true`にする（それまでは宣言しない）。`proto/paas/registry/`はPhase 2のリポジトリ管理gRPCと同時に作る
- [x] トークンエンドポイント（TDD、テナント分離の境界）: `Authorization: Basic`のServiceAccount（`client_id`/`client_secret`をHydraのClient Credentials grantで検証）とMinerva access token（ユーザー名固定、パスワードにtoken）の両方を受け付ける。scope（`repository:<project_id>/<repo>:pull,push`）ごとに`CheckPermission`を呼び、許可されたactionだけを含む短命トークン（既定5分）を署名して返す。権限がない、またはprojectが不一致のscopeは空のactionで返す（fail-closed）。`../`・`%2F`・大文字・プレフィックスの偽装を含む名前を拒否する
- [x] トークン発行を`pkg/auditlog`で記録（project/repository/要求action/許可action/principal）
- [x] **Phase 1レビュー（2026-10-01）の持ち越し**（(a)〜(g)すべて実装済みまたは見送り決定済み）: (a) ~~`tokenverify`の型付きエラーで503~~: **見送り**（2026-10-01）。`keyfunc/v3`はJWKSをバックグラウンドでキャッシュし、リクエスト単位では「未知のkid」と「取得失敗」を区別できない。型付きにすると偽造kidが503になるため、起動時の取得失敗（致命）だけが障害として現れる現状を維持する。(b) ~~認証失敗のセキュリティログ（client_id・送信元）~~: 2026-10-01実装済み（無効scopeも`registry: malformed scope dropped`としてprincipal・client_id・送信元・切り詰めたscopeをWarnログに残す）。(c) 任意の有効な資格情報が他projectの`denied`監査イベントを書ける点: ResourceID上限はscope検証（名前全体255文字以下）で抑えられていることを2026-10-01に確認済み。**実装済み**（2026-10-01、[ADR-0094](../adr/0094-registry-token-denied-audit-attribution-and-subject-claim.md) Decision 1〜3、ADR自体はproposed）: 権限のないprojectへの`denied`は対象Projectに記録し、同一（principal・project・repository・要求action）を60秒に1件へ抑制する（`services/registry/denied_dedupe.go`、上限10,000件のLRU。抑制数は`registry_audit_denied_suppressed`カウンタ）。成功イベントは抑制しない。(d) ~~`/metrics`を内部リスナーへ移す~~: 2026-10-01実装済み。`/metrics`を内部リスナー（`:8104`）へ移し、公開のトークンリスナー（`:8103`）は`/token`のみ（`cmd/registry-admin/http_mux_test.go`）。(e) ~~Basic資格情報の長さ上限（`MaxBasicCredentialLength`）、`HYDRA_PUBLIC_URL`/`JWKS_URL`/`TOKEN_REALM`のURL形式検証~~: 2026-10-01実装済み。(f) ~~`kid`付与~~: Phase 0で不要と確認（zotは`kid`無しで検証できる）。`sub`はprincipal IDのみで種別を含めない（ADR-0094 Decision 4）。(g) ~~`scripts/dev-bootstrap.sh`へのregistry用trusted SA・`init-catalog --service-name=registry`の追加~~: 2026-10-01実装済み（registry-adminの`:8104`が到達可能なときだけ実行。`bash -n`での構文検証のみで、実環境での実行は未確認）
- [x] トークン署名鍵をK8s Secretで管理。証明書更新の手順をRUNBOOKへ追記（2026-10-01: [RUNBOOK](../guides/RUNBOOK.md)「Container Registry」。zotの`cert`は1枚・`kid`無しで新旧の重複期間を作れないため、短い失効窓を許容する手順。**未検証**: zotが`cert`を再起動なしで再読込するか、実クラスタでの実施）
- [x] `cmd/registry-admin`の`main.go`/`config.go`/`audit.go`、Procfile・`.air/registry-admin.toml`への追加（opt-inターゲット）。既定ポートは`:8103`（token）・`:8104`（ServiceOperator、内部専用）

## Phase 2: リポジトリ管理gRPCとProject削除の連動

前提: Phase 1完了。

- [x] `ListRepositories`/`ListTags`/`DeleteRepository`/`DeleteTag`（2026-10-01実装）: `proto/paas/registry/v1/registry.proto`と`services/registry/{zot_client,repository_server}.go`。`/v2/_catalog`（スコープ`repository::pull`、`<project_id>.`をカーソルにして`<project_id>/`プレフィックスで絞り込み、`Link: rel="next"`でページング）・`tags/list`を、`registry-admin`自身が署名した短命トークン（`sub=registry-admin`、操作に必要な最小のaccessのみ）で呼ぶ（zotのadmin資格情報は不要）。削除は`registry.repositories.delete`のCheckPermissionの後にのみ実行し、一覧は`read`。権限チェックがzot呼び出しより先で、project_id・リポジトリ・タグはOCI文法で検証してからURL/トークン名を組む（`../`・`%2F`・大文字を拒否）。zotにリポジトリ削除APIは無いため`DeleteRepository`は全タグを削除し、タグの付かないマニフェストはzotのGCに任せる。削除成功は`registry.repository.delete`/`registry.tag.delete`として`pkg/auditlog`へ記録。zotの詳細エラーはログのみで、テナントには`Unavailable`/`Internal`の定型文だけを返す。RegistryServiceは別リスナー`:8105`（`REGISTRY_ADMIN_API_HTTP_ADDR`）で、トークンエンドポイント（`:8103`、ForwardAuthなし）とは分離。`REGISTRY_ADMIN_ZOT_URL`が必須。**未検証**: 実zotでのカタログ/タグ削除（fake zotでのみ確認。Phase 0検証スクリプトで`DELETE manifests/<tag>`・`_catalog`のbearer動作を実機確認すること）
- [x] `ServiceOperatorService.OnProjectDeleted(project_id)`の受け口（2026-10-01実装、[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md) Decision 3）: `ProjectPurger`が当該Projectの全リポジトリを削除（追加の猶予なし）し、タグが残るリポジトリ数で`DONE`（0）/`IN_PROGRESS`（>0）、削除自体の失敗は`FAILED`（理由つき）を返す。冪等で、タグ無しでカタログに残るリポジトリの殻はDONE扱い。`handles_project_deletion=true`を`DescribeCatalog`で申告。**zotのGC完了は待たない**（zotはGC完了を知らせる手段が無く、blobの回収は非同期。当初案の「GC完了までIN_PROGRESS」から変更）。実行順はBuildより後の段（[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)。ADR-0073 Decision 7を置き換え）。Traefikの`service-operator-registry-api`ルート（internal entryPoint、Host `registry-operator.*`、ForwardAuth付き、`:8104`）は2026-10-01に追加済み（`deploy/helm/traefik/dynamic/registry_routers_test.go`）。**未完了**: 実クラスタでProject Serviceから到達することの確認
- [x] Traefik `IngressRoute`（`registry.<domain>`、TLS、レート制限）。JWT検証のForwardAuthは適用しない（2026-10-01実装: `deploy/helm/traefik/dynamic/registry-ingress-routers.yml`と`local/`版。`/token`→registry-admin `:8103`（priority 200）、それ以外→zot `:5000`。どちらも`web`エントリポイントでForwardAuthなし、`minerva-registry-ratelimit`（IPあたり平均100/バースト200）と`minerva-strip-forwarded-principal-headers`を適用。`routers.yml`への統合禁止も`registry_ingress_test.go`で固定。ホスト・realmは環境ごとにzot.yamlと同時に置換。TLS終端はエントリポイント側の設定で、このファイルの範囲外）。**未確認**: 大きなblobのアップロードでのタイムアウト・リクエストサイズ制限（Traefikに既定のボディ上限は無くbufferingは付けていない。`respondingTimeouts`は静的設定側）を実機で確認すること
- [x] **kubelet用pull資格情報（Phase 0で方式変更）**（トークンエンドポイント側は2026-10-01実装: `REGISTRY_ADMIN_KUBELET_SERVICE_NAME`に一致するtrusted system serviceだけが`AuthorizeReadOnly`でIAM確認なしに全リポジトリの`pull`を得る。`push`は常に付与せず、名前だけで`trusted_system_services`でない主体は対象外、未設定なら無効。2026-10-01追記: 手順は[RUNBOOK](../guides/RUNBOOK.md)「Container Registry」、`dev-bootstrap.sh`は`registry-kubelet`SAを`--service-name=registry-kubelet`（`--operator-endpoint`無し）で登録し`REGISTRY_ADMIN_KUBELET_SERVICE_NAME`を設定（`bash -n`のみ・実環境未実行。名前付き行がendpoint/lifecycle無しで`ListRegisteredServices`に現れるが、ALWAYS_ON扱い・削除連動なしでカスケードへの影響は無いことをコード上で確認）。**未完了**: 実containerdでの結合確認）: htpasswdはbearerと併用できないため、kubelet用の専用ServiceAccount（trusted system service）をトークンエンドポイントが受け付け、全リポジトリの`pull`のみのトークンを返す専用経路を実装する（TDD）。その資格情報を、ノードのcontainerdのレジストリ設定へ配布する手順をドキュメント化（配布・ローテーションはインフラ側の責務） **（2026-10-06更新、ADR-0073 8節）** クラスタごとの資格情報に変更: `service_name`は`registry-kubelet-<cluster_id>`、有効化は`REGISTRY_ADMIN_KUBELET_ENABLED`（旧`REGISTRY_ADMIN_KUBELET_SERVICE_NAME`は廃止）。要求scopeのProjectの`cluster_id`（`GetProjectState`応答、無効化なしでキャッシュ）が資格情報のクラスタと一致するときだけ`pull`、引けなければfail-closed。
- [x] 使用量の集計（2026-10-01実装、[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)）: `services/registry/usage.go`の`UsageCollector`が15分ごとにzotのカタログ・全タグのマニフェストを走査し、`registry_project_repositories`・`registry_project_tags`・`registry_project_bytes`を`project_id`ラベルのゲージで公開する。バイト数はProject内でdigest重複を除いた config+layer（image indexは子マニフェストまで辿る）の合計で、マニフェスト自体のサイズは含まない。走査失敗時は直前のスナップショットを保つ。テナント向けの参照API・画面は作らない。クォータの強制はv1スコープ外（ADR-0073 Risks）。**未検証**: 実zotでの走査時間（全タグのマニフェストGETを直列に行う）。大規模になったら並列化かzotのメタデータ検索を検討する
- [x] カバレッジ確認: `services/registry`80%以上（2026-10-01: 92.8%）

## Phase 3: 認可権限カタログ登録・横断的関心事の配線

- [x] `registry`パッケージの`AllPermissionKeys`と`cmd/iam-admin`の`seed-iam-permissions`への同梱（2026-10-01確認: カタログはADR-0029のpull型で、`DescribeCatalog`が`PermissionSpecs`を返し`init-catalog --service-name=registry`で登録される。storageと同じく`seed-iam-permissions`への同梱は不要）
- [x] 基本ロール（scout/tactician/strategos、[ADR-0052](../adr/0052-rename-basic-roles-to-scout-tactician-strategos.md)）への新規permissionのtier割り当て（2026-10-01確認: `read`=reader、`write`/`delete`=writer。`services/registry/permissions.go`）（[ADR-0029](../adr/0029-permission-tier-and-pull-based-catalog-registration.md)）
- [x] `pkg/authz`クライアント配線の確認（2026-10-01確認: `cmd/registry-admin/main.go`の`authz.Dial`をトークンエンドポイントとRepositoryServerの両方が共有）
- [x] 監査ログ: トークン発行・リポジトリ/タグ削除が`pkg/auditlog`で送信されることの確認（2026-10-01確認: `token_handler_test.go`・`repository_server_test.go`）
- [x] Observability: 既存gRPCインターセプタの適用確認（2026-10-01確認: RegistryService・ServiceOperatorServiceの両ハンドラに`otelconnect`インターセプタを適用）

## Phase 4: CLI/SDK/MCP/Web Console/docs-portal統合

前提: Phase 1〜3完了。以下は分離前の文書には項目が無かったため、着手時にスコープ（どこまで公開するか）を再確認する。

- [x] `docker login`/`docker push`の利用手順のドキュメント（2026-10-01: [container-registry-design.md](../design/container-registry-design.md)「利用手順」。ServiceAccountとaccess token（ユーザー名`minerva-token`）の両方、publisherロール、削除はdockerから不可）
- [x] `sdk/go/registry`を`paas.Client`に配線し、`cli/pkg/registry`サブコマンドでリポジトリ・タグの一覧/削除を提供（2026-10-01実装: `minerva repositories list|delete`・`minerva repositories tags list|delete`。削除は`--yes`で確認省略。`ListRepositories`/`ListTags`はページングが無いためSDKはスライスを返す）
- [x] MCP Adapter統合確認（2026-10-01: `make docs`で`generated/mcp/{tenant,operator}.json`にregistryのツールが反映されることを確認。proto annotationからの自動生成、[ADR-0035](../adr/0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)）
- [x] Web Console: リポジトリ・タグの一覧と、確認ダイアログ付きの削除（2026-10-01実装: `web/console/src/features/registry`、`/repositories`、サイドバーに`Repositories`。`api-client`に`registryAdmin`を追加。作成画面・使用量表示は作らない。**ダイジェスト表示は見送り**: `ListTags`がタグ名しか返さないため。tenant向けRegistryServiceのTraefikルート`web-console-registry-admin-api`（public `web`エントリポイント・ForwardAuth、`:8105`）が本番・ローカルとも無かったので同時に追加（`deploy/helm/traefik/dynamic/registry_routers_test.go`）。**未確認**: 実ブラウザでの目視確認（vitestのみ）、Operator Consoleには無し）
- [x] docs-portal向けリファレンス生成対象への反映確認（2026-10-01: `make docs`でCLI/SDK/MCPの生成物にregistryが追加されることを確認）

## 撤回した項目（ADR-0073）

- ~~`EnvironmentReconciler`のNetworkPolicy拡張: テナントNamespaceからzotへのPod egressを塞ぐ~~: 全経路を認証必須にしたため廃止。`EnvironmentReconciler`はレジストリを知らない
- ~~pull資格情報は要求しない~~: kubelet用のクラスタ共通の読み取り専用資格情報をノード側に置く方式に置き換え
- zot自身のUI・脆弱性スキャン連携はv1スコープ外のまま（YAGNI）

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- OPS-08 pull-throughキャッシュ、filerの外部化、registryのワークロード向けルート
