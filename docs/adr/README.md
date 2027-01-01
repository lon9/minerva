# Architecture Decision Records

minerva PaaS基盤のアーキテクチャ決定を記録する。詳細な設計背景は [control-plane-architecture.md](../architecture/control-plane-architecture.md)、[iam-service-design.md](../design/iam-service-design.md)、[web-console-design.md](../design/web-console-design.md) を参照。

**番号の扱い。** 番号は採番したら再利用しない。取り下げたADRはファイルを削除し、この表に`withdrawn`の行（リンクなし）を残す。欠番は0129、0170〜0172で、いずれも取り下げ。Statusの値は[template.md](template.md)を参照。

| ADR | Title | Status | Date |
|-----|-------|--------|------|
| [0001](0001-go-as-control-plane-language.md) | コントロールプレーンの実装言語にGoを採用 | accepted | 2026-09-04 |
| [0002](0002-traefik-as-edge-gateway.md) | Edge GatewayにTraefikを採用 | accepted | 2026-09-04 |
| [0003](0003-crd-based-state-management.md) | CRDベースの状態管理を正とする | accepted | 2026-09-04 |
| [0004](0004-flat-user-project-no-organization.md) | Phase1ではOrganizationを作らずフラットなUser→Project構造にする | accepted | 2026-09-04 |
| [0005](0005-iam-three-process-separation.md) | IAMをAdmin/Authz/Authz Node Agentの3プロセスに分離 | accepted | 2026-09-04 |
| [0006](0006-hydra-jwt-access-token-strategy.md) | Hydraのaccess token戦略に`jwt`を採用 | accepted | 2026-09-04 |
| [0007](0007-no-automatic-cross-idp-account-merge.md) | 複数IdP間のアカウントをメール一致で自動統合しない | accepted | 2026-09-04 |
| [0008](0008-custom-bitmask-rbac-over-opa.md) | 独自ビットマスクRBACを採用し外部ポリシーエンジンは導入しない | accepted | 2026-09-04 |
| [0009](0009-daemonset-over-sidecar-for-l1-cache.md) | L1キャッシュの配置にDaemonSetを採用 | accepted | 2026-09-04 |
| [0010](0010-unix-domain-socket-for-node-agent.md) | Node AgentはUnix Domain Socketでローカル公開する | accepted | 2026-09-04 |
| [0011](0011-two-tier-cache-invalidation.md) | キャッシュ無効化はL2をpush型即時削除、L1はTTLのみとする | accepted | 2026-09-04 |
| [0012](0012-fail-closed-authz-with-node-agent-fallback.md) | 認可はfail-closedを原則とし、Node Agent障害時はIAM Authzへ直接フォールバックする | accepted | 2026-09-04 |
| [0013](0013-react-vite-spa-for-web-console.md) | Web ConsoleにReact + TypeScript + Vite製SPAを採用 | accepted | 2026-09-04 |
| [0014](0014-connect-rpc-for-browser-api-access.md) | ブラウザ↔GatewayのAPI通信にConnect Protocolを採用 | accepted | 2026-09-04 |
| [0015](0015-spa-token-storage-without-bff.md) | Web ConsoleはBFFを介さずSPA単体でPKCEトークンをメモリ保持する | accepted | 2026-09-04 |
| [0016](0016-oss-public-cloud-positioning-web-console.md) | OSS配布・セルフホスト型「パブリッククラウド構築基盤」への位置付け転換に伴うWeb Console方針 | accepted | 2026-09-04 |
| [0017](0017-operator-authority-separated-from-tenant-rbac.md) | Platform Operator権限をTenant向けRBACから分離し、Web Consoleを2アプリに分割する | accepted | 2026-09-04 |
| [0018](0018-cli-device-authorization-grant.md) | CLIのユーザー認証にOAuth2 Device Authorization Grantを採用 | accepted | 2026-09-05 |
| [0019](0019-iam-admin-bridges-device-flow-to-hydra.md) | IAM AdminがDevice Authorization Grantを自前実装し、Hydraへの認可コードフローとしてブリッジする | superseded by 0166 | 2026-09-05 |
| [0020](0020-project-service-owner-bootstrap-bypass.md) | Project Service経由の初期Owner付与は、CheckPermissionを経由しないIAM Admin側の限定的バイパスで実現する | superseded by [0025](0025-trusted-system-service-role-binding-registry.md) | 2026-09-07 |
| [0021](0021-organization-as-separate-service.md) | Organization階層はProject Serviceに統合せず、独立したOrganization Serviceとして実装する | accepted | 2026-09-07 |
| [0022](0022-iam-platform-admin-network-boundary.md) | カタログ登録・ブートストラップ操作は、CheckPermissionを介さないネットワーク境界保護の別ポート/別protoに分離する | accepted | 2026-09-08 |
| [0023](0023-operator-only-rpcs-on-platform-admin-service.md) | Operator専用のユーザー向けRPC（アクセス申請・Operator管理）をIamPlatformAdminServiceに集約し、ForwardAuthを追加する | accepted | 2026-09-09 |
| [0024](0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md) | カタログ登録・ブートストラップRPCにもrequireOperatorガードを適用する | accepted | 2026-09-09 |
| [0025](0025-trusted-system-service-role-binding-registry.md) | 内部システムServiceAccount向けRoleBinding付与は、Operator管理の信頼済みSAレジストリ + IamPlatformAdminService専用RPCに置き換える | accepted | 2026-09-09 |
| [0026](0026-generalize-internal-service-account-creation.md) | 内部ServiceAccountの作成/一覧を、名前を汎用化した新RPC（CreateInternalServiceAccount/ListInternalServiceAccounts）として追加する | accepted | 2026-09-10 |
| [0027](0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md) | テナントCLI/SDKとは別にOperator向けCLI/SDK（minerva-operator）を新設し、cmd/iam-adminのブートストラップCLIフラグを廃止する | accepted | 2026-09-10 |
| [0028](0028-rename-basic-roles-and-seed-via-migration.md) | 基本ロールをowner/editor/viewerからadmin/writer/readerに改称し、ロール行をDBマイグレーションでseedする | accepted | 2026-09-10 |
| [0029](0029-permission-tier-and-pull-based-catalog-registration.md) | パーミッションにtierを導入して基本ロールの権限集合を導出し、他サービスのカタログはIAMが能動的に取得する | accepted | 2026-09-10 |
| [0030](0030-project-service-enablement.md) | プロジェクト単位のサービス有効化/無効化と、有効化時の自己申告的RoleBinding付与 | accepted | 2026-09-10 |
| [0031](0031-grant-project-admin-role-rpc.md) | Project Service向けに、admin基本ロールをサーバー側で解決して付与する専用RPC `GrantProjectAdminRole` を追加する | accepted | 2026-09-10 |
| [0032](0032-redis-to-valkey-migration.md) | L2キャッシュのミドルウェア/クライアントをRedisからValkeyへ移行する | accepted | 2026-09-14 |
| [0033](0033-mcp-adapter-reuses-cli-sdk-auth-via-stdio-first.md) | MCP AdapterはPhase 1をstdio転送に限定し、CLI/SDKの認証基盤をそのまま再利用する。破壊的操作の確認にはMCP elicitationを使う | superseded by [0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)（転送・認証のみ） | 2026-09-14 |
| [0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md) | MCP AdapterのPhase 1をStreamable HTTP転送に変更し、MCP Adapter自身がOAuth 2.1 Resource Serverとなる | accepted | 2026-09-14 |
| [0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md) | MCPツールはprotoのcustom optionとランタイムreflectionから自動生成し、個別対応が必要なRPCのみ手書きにする | accepted | 2026-09-14 |
| [0036](0036-mcp-adapter-tenant-operator-audience-split.md) | MCP Adapterをテナント向け/オペレータ向けの2リスナーに分割する | accepted | 2026-09-15 |
| [0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md) | テナント/オペレータ向けリファレンスドキュメントは、サーフェスごとに既存ツールから生成し、統一ドキュメント生成基盤は新設しない | accepted | 2026-09-15 |
| [0038](0038-docs-portal-served-as-public-route-in-existing-consoles.md) | ドキュメントポータルは新規サービスを立てず、既存の2 Web Consoleに未認証で読める公開ルートとして組み込む | accepted | 2026-09-15 |
| [0039](0039-otel-collector-central-deployment-not-daemonset.md) | OTel Collectorは中央Deployment（DaemonSetではない）として配置する | accepted | 2026-09-15 |
| [0040](0040-jaeger-as-self-hosted-trace-backend.md) | トレースバックエンドにJaeger（Badgerストレージ）を採用する | accepted | 2026-09-15 |
| [0041](0041-no-unified-dashboard-use-backend-native-uis.md) | 統一可視化レイヤーは導入せず、Jaeger UI/Prometheus標準UIをそのまま使う | accepted | 2026-09-15 |
| [0042](0042-remove-bootstrap-project-service-account-rpc.md) | `BootstrapProjectServiceAccount` RPC・CLIサブコマンド・SDKメソッドを削除し、`CreateInternalServiceAccount`に一本化する | accepted | 2026-09-16 |
| [0043](0043-rename-rotate-project-service-account-secret.md) | `RotateProjectServiceAccountSecret`を`RotateServiceAccountSecret`に改称し、CLIを`service-accounts`配下に移す | accepted | 2026-09-16 |
| [0044](0044-audit-log-storage-strategy.md) | 監査ログの永続化はClickHouse（ホット層）+テナント所有オブジェクトストレージ（アーカイブ層）の2層とし、スケーラビリティを最優先する | accepted | 2026-09-16（09-21改訂） |
| [0045](0045-nats-jetstream-as-platform-message-broker.md) | メッセージブローカーにNATS JetStreamを採用し、テナント向けPubSubに用いる（内部通知への適用は0053で撤回、Platform状態イベントへの適用は[0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)で追加） | accepted（0090により一部利用開始、amended by 0090） | 2026-09-21（09-23改訂） |
| [0046](0046-tenant-pubsub-hybrid-exposure.md) | テナント向けPubSubは管理系をgRPC API、データ系をスコープ付き短命認証情報によるNATS直接接続とする（ハイブリッド） | accepted | 2026-09-21 |
| [0047](0047-audit-log-ingest-via-kafka.md) | 監査ログの配送経路にApache Kafkaを採用する | superseded by [0048](0048-audit-log-ingest-without-broker.md) | 2026-09-21 |
| [0048](0048-audit-log-ingest-without-broker.md) | 監査ログの記録経路にブローカーを置かず、送信元のプロセス内キューからaudit-writerへgRPCで直接送る | accepted | 2026-09-21 |
| [0049](0049-platform-status-via-access-token-claims.md) | プラットフォームレベルの地位（Operator・信頼済みSA）はaccess tokenのclaimで伝え、下流は共通の`Caller`型で判定する | accepted | 2026-09-21 |
| [0050](0050-audit-log-ingest-authn-authz.md) | 監査ログのingest RPCは、access tokenのローカル検証と信頼済みシステムサービスclaimで認証・認可する | accepted | 2026-09-21 |
| [0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md) | 監査ログのアーカイブ書き込みは、専用の権限キーを設けず、ストレージサービスの書き込み専用の事前定義ロールで認可する | accepted | 2026-09-21 |
| [0052](0052-rename-basic-roles-to-scout-tactician-strategos.md) | 基本ロールをadmin/writer/readerからscout/tactician/strategosに改称する | accepted | 2026-09-22 |
| [0053](0053-notification-ingest-without-broker.md) | Notification Serviceのingestにブローカーを置かず、送信元のプロセス内キューからnotification-workerへgRPCで直接送る | accepted | 2026-09-23 |
| [0054](0054-notification-scope-and-permission-gated-fanout.md) | Notificationは4つのscope（PRINCIPAL/PROJECT/GLOBAL/OPERATOR）を持ち、PROJECT/OPERATORは通知専用permission_keyでfan-outし、既読は統一テーブルで管理する。リアルタイム配送はPostgres LISTEN/NOTIFYを使う | accepted | 2026-09-23 |
| [0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md) | Notification Serviceのfan-out用RoleBinding読み取りは、IamPlatformAdminServiceの無条件バイパスRPCではなく、project作成時に自己申告的に付与された`iam.security.reviewer`RoleBindingを使う | accepted | 2026-09-24 |
| [0056](0056-operator-authored-notifications.md) | Operatorが手動で通知を送信できる`SendNotification`を追加し、Notification Serviceは自分自身のsource serviceとして`notification.notifications.receive`を新規登録する | accepted | 2026-09-24 |
| [0057](0057-internal-project-core-service-enablement.md) | 内部用ProjectへのCoreServiceEnabler適用を、Operatorが起動する`ProjectPlatformAdminService.EnableCoreServicesForInternalProject`で行う | accepted | 2026-09-24 |
| [0058](0058-organization-service-membership-and-mandatory-project-scope.md) | Organization Serviceの認可モデルは自己完結型メンバーシップとし、ProjectはOrganizationへの所属を必須とする | accepted | 2026-09-24 |
| [0059](0059-environment-crd-for-namespace-bootstrap.md) | EnvironmentのK8s Namespace払い出しは新設するEnvironment CRDをApplication Serviceが作成しOrchestratorがreconcileする方式で行う | accepted | 2026-09-28 |
| [0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md) | Release Serviceのロールアウト戦略はv1でプレーンK8sを自前実装し、Argo Rollouts/Knativeは採用しない | superseded by 0071 | 2026-09-28 |
| [0061](0061-storage-service-self-hosted-seaweedfs.md) | テナント向けオブジェクトストレージは自前ホストのStorage Service（SeaweedFS）として提供する | accepted (Decision 2は0072で置き換え) | 2026-09-28 |
| [0062](0062-self-hosted-container-registry-zot-on-storage-service.md) | コンテナレジストリは自前ホストのzotとし、blobストレージにStorage Serviceを流用する | accepted (Decision 2・3は0073で置き換え) | 2026-09-28 |
| [0063](0063-workload-identity-federation-consolidated-in-iam.md) | テナントワークロードのWorkload IdentityはK8sネイティブOIDC federationとし、IAMに統合する | accepted | 2026-09-28 |
| [0064](0064-faas-as-separate-function-crd-caas-first.md) | 将来のFaaSはApplication CRDを転用せず別のFunction CRDとし、CaaSを先に実装する | accepted | 2026-09-28 |
| [0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md) | テナント向けバケットの作成主体はEnvironmentReconciler単独とし、上書き防止はSeaweedFSのバージョニングで担保する | accepted (Decision 1は0072で置き換え) | 2026-09-28 |
| [0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md) | Storage ServiceはSeaweedFSのSTSへ自身の資格情報でAssumeRoleし、AssumeRoleWithWebIdentityは使わない | accepted | 2026-09-28 |
| [0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md) | ExchangeWorkloadIdentityTokenが返すaccess tokenはHydraのRFC 7523 JWT Bearer grant経由で発行する | accepted | 2026-09-28 |
| [0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md) | Environment削除時のNamespace・バケットは猶予期間付きのOnEnvironmentDeletedフックで後始末する | accepted (バケット関連部分は0072で置き換え) | 2026-09-28 |
| [0069](0069-build-push-credentials-isolated-in-separate-container.md) | Build実行はビルドコンテナとpushコンテナを分離し、レジストリ資格情報をテナントコードから隔離する | accepted | 2026-09-28 |
| [0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md) | Build実行Podのサンドボックス方式はgVisor(runsc)を必須のRuntimeClassとし、フォールバックは設けない | accepted | 2026-09-28 |
| [0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md) | Release Serviceのロールアウトは最初からFlaggerに委譲し、テナントIngressはTraefik IngressRoute、メトリクスはPrometheus形式に統一する | accepted | 2026-09-29 |
| [0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md) | BucketはEnvironmentから切り離したProjectスコープの独立CRDとし、Storage Serviceが単独で作成・削除する | accepted (OnProjectDeletedの発火時点と契約は0074で置き換え) | 2026-09-29 |
| [0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md) | コンテナレジストリはApplication実行基盤から独立したProjectスコープの汎用サービスとし、IAM連携のトークン認証でユーザーに直接公開する | accepted (OnProjectDeletedの発火時点と契約は0074で、kubelet pull資格情報とDecision 8は0132で置き換え) | 2026-09-29 |
| [0074](0074-project-lifecycle-soft-delete-and-async-cascade.md) | Projectは論理削除（猶予期間付き）とし、後始末は依存順・非同期・状態管理付きのカスケードで各サービスへ委譲する | accepted | 2026-09-29 |
| [0075](0075-service-lifecycle-declaration-in-service-operator-contract.md) | サービスは依存関係とライフサイクルの性質を`ServiceOperatorService`で自己申告し、Project Serviceが有効化・削除の順序を導く | accepted | 2026-09-29 |
| [0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md) | 制御プレーンの基盤サービスは常時有効、ユーザーのワークロード機能は`EnableService`による任意加入とする | accepted | 2026-09-29 |
| [0077](0077-operator-console-service-graph-and-project-deletion-status.md) | Operator Consoleにサービス依存グラフとProject削除状況の可視化を設け、失敗したタスクの再試行・スキップを運用者に許す | accepted | 2026-09-29 |
| [0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md) | Pod templateはRelease.specに置き、Config/SecretsはEnvironmentスコープの不変ConfigRevision CRD＋K8s Secretで持つ（ミドルウェアなし） | accepted | 2026-09-29 |
| [0079](0079-workload-observability-service-victorialogs-and-fixed-metrics.md) | ワークロードのログ・メトリクスは独立したWorkload Observability Serviceが提供し、ログはVictoriaLogsで7日保持、メトリクスは固定クエリのみとする | accepted | 2026-09-29 |
| [0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md) | テナントの既定ホスト名はスラッグ＋ハッシュ接尾辞とし、ワイルドカード証明書と専用entryPoint・別ドメインで公開する | accepted | 2026-09-29 |
| [0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md) | テナントの実行PodはgVisor必須・PSS restricted、NamespaceはNetworkPolicy既定拒否とEnvironmentごとのQuotaで隔離する | accepted | 2026-09-29 |
| [0082](0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md) | CRDが正であることの運用（etcdスナップショット・CEL不変検証・informer索引付きList・孤児レポート） | accepted | 2026-09-29 |
| [0083](0083-release-build-retention-gc-and-build-limits.md) | Release/Buildの履歴保持とGC、イメージタグの後始末、Buildの実行上限 | accepted | 2026-09-29 |
| [0084](0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md) | Gitソース: 認証情報・コミット固定・webhookによる自動ビルド・レジストリキャッシュ | accepted | 2026-09-29 |
| [0085](0085-worker-application-kind-and-job-crd-on-native-batch.md) | 非HTTPワークロード: worker種別のApplicationとK8s batchに乗るJob CRD | accepted | 2026-09-29 |
| [0086](0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md) | 自動scale-to-zeroの代わりに明示的なApplicationの停止・再開を採る | accepted | 2026-09-29 |
| [0087](0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md) | サプライチェーン（スキャン・SBOM・署名）と利用量の元データ（Meteringサービスは作らない） | accepted | 2026-09-29 |
| [0088](0088-external-image-allowlist-with-digest-pinning.md) | 外部イメージ（existingImage）は許可リスト方式とし、ダイジェストで固定する | accepted | 2026-09-29 |
| [0089](0089-dev-cluster-meets-sandbox-requirements-instead-of-code-level-switch.md) | 開発環境はクラスタ側を要件に合わせ、コード側にサンドボックスの無効化スイッチを設けない | accepted | 2026-09-29 |
| [0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md) | サービス間の状態イベントにNATS JetStream（Platformクラスタ）を使い始め、Project状態の認可反映を最初の用途とする | accepted | 2026-09-29 |
| [0091](0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md) | DockerfileビルドはKanikoではなくrootless BuildKitとし、env NamespaceはPSS baseline＋VAPで補う | accepted | 2026-09-30 |
| [0092](0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md) | 内部システムバケットは各サービスがStorage PlatformのRPCで作成し、名前空間は呼び出し元のサービス名で決める | accepted | 2026-10-01 |
| [0093](0093-zot-s3-credentials-via-loopback-credential-sidecar.md) | zotのS3資格情報は、Pod内のloopback資格情報サイドカーがStorage Platform RPCから取得して供給する | accepted | 2026-10-01 |
| [0094](0094-registry-token-denied-audit-attribution-and-subject-claim.md) | レジストリのトークン拒否は対象Projectに帰属させ重複を抑制する。トークンの`sub`はprincipal IDのみとする | accepted | 2026-10-01 |
| [0095](0095-control-plane-helm-library-chart-and-per-binary-images.md) | control-planeサービスは共通のlibrary chartとサービスごとのchartでデプロイし、イメージはバイナリごとに作る | accepted | 2026-10-03 |
| [0096](0096-traefik-internal-entrypoint-single-instance-and-cluster-dns-operator-hosts.md) | Traefikのinternal entryPointは1つのTraefikに持たせて公開Serviceに載せず、内部ホスト名はクラスタ内DNSのServiceにする | accepted | 2026-10-03 |
| [0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md) | 実行基盤の規模はワークロードクラスタを複数持つ（マルチクラスタ）ことで賄う | accepted | 2026-10-05 |
| [0098](0098-service-group-role-grants-with-declared-grantable-roles.md) | サービスの自己申告RoleBindingは「サービスグループ」宛にし、付与できるロールはサービスが`DescribeCatalog`で宣言してIAMが検査する | accepted | 2026-10-06 |
| [0099](0099-multi-cluster-observability-data-stays-in-workload-clusters.md) | マルチクラスタの観測データはワークロードクラスタ内に置き、Platformはapiserverのservice proxy経由で参照する | accepted | 2026-10-06 |
| [0100](0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md) | 未有効のOPT_INサービスの権限をIAMの実効権限から落とし、拒否理由を「未有効」と「権限不足」に区別する | accepted | 2026-10-07 |
| [0101](0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md) | Web ConsoleはS3クライアントとしてバケットのオブジェクトを直接操作し、資格情報は操作ごとに取り直す | accepted | 2026-10-07 |
| [0102](0102-provisioning-progress-ui-uses-get-as-truth-and-notifications-as-refetch-signal.md) | プロビジョニング進捗のUI反映は、リソースの`Get`を正本とし、通知は再取得の合図にとどめる | accepted | 2026-10-10 |
| [0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md) | Routing Serviceはドメインの請求（claim）をPlatformのPostgresに持ち、実体化はワークロードクラスタの`CustomDomain` CRDとcontrollerに任せる | accepted | 2026-10-09 |
| [0104](0104-custom-domain-ownership-by-txt-token-and-routing-target-dns-check.md) | カスタムドメインの所有権はTXTトークンで証明し、ルーティング先のDNSが向いてから初めて実体化する | accepted | 2026-10-09 |
| [0105](0105-custom-domain-tls-per-domain-cert-manager-http01.md) | カスタムドメインのTLSはドメインごとのcert-manager証明書（HTTP-01）とし、持ち込み証明書・ワイルドカード・TCPはv1の対象外にする | accepted | 2026-10-09 |
| [0106](0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md) | PubSub ServiceはTopic/SubscriptionをPostgresで管理しTenantクラスタのNATSへ収束させ、データ系の認証情報はAccount署名鍵で発行する短命user JWTにする | accepted | 2026-10-12 |
| [0107](0107-nats-operator-signing-key-rotation-via-operator-signing-keys.md) | NATSのオペレーター鍵はID鍵と署名鍵に分け、署名鍵をローテーションしてID鍵は`pubsub-admin`に渡さない | accepted | 2026-10-12 |
| [0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md) | FaaSの実行基盤はKnative ServingのConfigurationを直接使い、公開・内部ともTraefikのIngressRouteを自前生成する | accepted | 2026-10-12 |
| [0109](0109-function-model-immutable-versions-http-contract-and-limits.md) | Functionは不変のFunctionVersionを切り替えるモデルとし、HTTP契約・同時実行・タイムアウトを固定する | accepted | 2026-10-12 |
| [0110](0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md) | Functionのトリガーは HTTP と スケジュールをv1とし、PubSubは専用ディスパッチャで後続フェーズにする | accepted | 2026-10-12 |
| [0111](0111-function-invocation-auth-iam-default-via-forwardauth.md) | Functionの呼び出し認証は既定をIAM(Bearer＋`function.invoke`権限)とし、公開エンドポイントのper-router ForwardAuthで検証する | accepted | 2026-10-12 |
| [0112](0112-custom-domain-target-ref-generalization-for-function.md) | カスタムドメインの参照先を`targetRef`（Application \| Function）に一般化し、Functionの公開経路は`status.route`のmiddleware付きで渡す | accepted | 2026-10-16 |
| [0113](0113-function-invoke-rpc-calls-public-endpoint-with-forwarded-caller-token.md) | Web Consoleからの試し実行は`InvokeFunction` RPCで行い、Functionの公開エンドポイントを呼び出し元のトークンを転送して呼ぶ | accepted | 2026-10-17 |
| [0114](0114-function-inline-source-in-build-crd-edited-from-web-console.md) | Functionのソースを`inline`としてBuild CRDに持たせ、Web Consoleで編集して`DeployFunction`で反映する | accepted | 2026-10-17 |
| [0115](0115-pubsub-console-message-check-via-publish-and-peek-rpcs.md) | PubSubのメッセージ確認用にPublishMessage・PeekMessages RPCを管理APIへ加える | accepted | 2026-10-17 |
| [0116](0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md) | Database ServiceはCloudNativePGで、Databaseごとに専用のPostgresインスタンスを`Database` CRDから実体化する | accepted | 2026-10-17 |
| [0117](0117-database-connection-in-cluster-only-with-secret-reference-and-credentials-permission.md) | Databaseへの接続はv1ではクラスタ内に限り、資格情報はSecret参照で注入し、平文取得は専用権限にする | accepted | 2026-10-17 |
| [0118](0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md) | DatabaseのバックアップとPITRはBarman Cloud PluginでStorage Serviceのシステムバケットに置き、復元は常に新しいDatabaseとして行う | accepted | 2026-10-17 |
| [0119](0119-database-external-access-opt-in-sni-passthrough-with-ip-allowlist.md) | Databaseのクラスタ外接続は`externalAccess`のopt-inとし、TraefikのSNIパススルー・IP許可リスト・接続数制限で受ける | proposed | 2026-10-17 |
| [0120](0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md) | ログインのIdPを汎用OIDC＋GitHubに一般化し、DB管理・エンベロープ暗号化でsecretを保管する | accepted | 2026-10-19 |
| [0121](0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md) | privateリポジトリのデプロイをGitHub App（installation token）で行い、先にGitCredential管理APIを備える | accepted | 2026-10-20 |
| [0122](0122-application-access-auth-iam-or-public-via-forwardauth.md) | Applicationの公開エンドポイントに認証モード`IAM \| PUBLIC`を設け、`IAM`はFunctionと同じper-router ForwardAuthで検証する | accepted | 2026-10-21 |
| [0123](0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md) | Metering Serviceを小さな別サービス（`metering-admin`）として作り、既存メトリクスから導いた1時間単位の使用量をPostgresに確定保存する（ADR-0087の一部を置き換える） | accepted | 2026-10-22 |
| [0124](0124-web-console-url-scoped-routing-and-vercel-style-ux.md) | Tenant ConsoleのスコープをURLパスに入れ、一覧→詳細→タブの階層でページ遷移させる | accepted | 2026-10-23 |
| [0125](0125-platform-automation-via-trusted-system-service-on-operator-rpcs.md) | Operator専用RPCの大半は信頼済みシステムサービスにも開き、プラットフォーム運用の自動化にSDK（client credentials）を使えるようにする | accepted | 2026-10-24 |
| [0126](0126-deliver-operator-scope-notifications-to-flagged-trusted-service-accounts.md) | OPERATORスコープの通知を、受信を明示した信頼済みServiceAccountにも配信する | accepted | 2026-10-24 |
| [0127](0127-operator-may-call-read-only-trusted-service-lookups.md) | 読み取り専用で呼び出し元の身元を使わない、信頼済みサービス専用のRPCは、Operatorにも開く | accepted | 2026-10-24 |
| [0128](0128-ai-credentials-byok-in-dedicated-ai-service.md) | サーバー側AIは専用の`ai`サービスで動かし、LLMのキーはテナントが持ち込む（BYOK） | accepted | 2026-10-31 |
| 0129 | エージェント用ServiceAccountの種別（`kind=agent`）とtier上限（取り下げ。ADRファイルは削除済み、番号は再利用しない） | withdrawn | 2026-10-31 |
| [0130](0130-declarative-apply-with-names-field-mask-updates-and-etag.md) | 宣言的な`minerva apply`を、名前による同一性・FieldMask更新・etagで実現する | accepted | 2026-11-01 |
| [0131](0131-workload-clusters-export-traces-directly-to-the-platform-collector.md) | ワークロードクラスタのTraefikのトレースは、Platformのcollectorへ直接OTLPで送る | accepted | 2026-11-08 |
| [0132](0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md) | kubeletのイメージpullは、PodのServiceAccountトークンからProject単位の主体（Project agent）を導出し、CheckPermissionに一本化する（ADR-0073 Decision 4の一部・Decision 8を置き換える） | accepted | 2026-11-11 |
| [0133](0133-record-denied-permission-checks-in-the-shared-permcheck-guard.md) | 認可拒否の監査記録は共通ガード`permcheck.Require`で対象Projectに`denied`として残す | accepted | 2026-11-11 |
| [0134](0134-issue-workload-cluster-client-certificates-through-kubernetes-csr-pulled-by-the-platform.md) | ワークロードクラスタのmTLSクライアント証明書は、Kubernetes CSR APIで要求し、Platformが各クラスタのCSRを取りに行って署名する | proposed | 2026-11-12 |
| [0135](0135-notification-external-destinations-slack-discord.md) | 通知の外部宛先（Slack / Discord）を、Operator と Project 管理者が登録できるようにする | accepted | 2026-11-15 |
| [0136](0136-resources-report-one-common-status-and-a-single-terminal-state-rule.md) | リソースは共通の `ResourceStatus`（粗い列挙＋理由＋文）で状態を返し、終端状態を1つの規則で判定する | accepted | 2026-11-18 |
| [0137](0137-per-store-rpo-rto-and-backup-destinations.md) | ストアごとのRPO / RTOを表で定め、バックアップはクラスタ外の別の障害ドメインにも置く | accepted | 2026-11-19 |
| [0138](0138-build-logs-stream-live-from-the-build-pod.md) | Buildの実行中ログは、サーバーストリームのRPCでBuild Podから直接流す | accepted | 2026-11-20 |
| [0139](0139-user-deactivation-and-revocation-bounded-by-the-access-token-lifetime.md) | 利用者の無効化と権限の取り消しは、アクセストークンの寿命（10分）を上限の遅れとして保証する | accepted | 2026-11-20 |
| [0140](0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md) | ワークロードクラスタの喪失からの復旧は、同じクラスタをetcdスナップショットから戻す方法に限り、別クラスタへの移設は当面設計しない | accepted | 2026-11-20 |
| [0141](0141-in-cluster-traffic-is-encrypted-by-cilium-wireguard-and-status-listeners-reverify-the-jwt.md) | クラスタ内通信はCilium透過暗号化（WireGuard）で守り、地位に関わるリスナーはJWTを再検証する | accepted | 2026-11-20 |
| [0142](0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md) | Platform（IAM Authz）が不通のとき、IAMモードのテナントエンドポイントはfail-closedのままとし、許可済みの主体が通り続ける上限を30秒とする | accepted | 2026-11-20 |
| [0143](0143-first-release-deployment-units-migration-jobs-crd-v1beta1-helmfile.md) | 初回リリースの構成は、マイグレーション専用Job・CRD `v1beta1`・helmfileに決める | accepted | 2026-11-21 |
| [0144](0144-one-architecture-per-cluster-with-multiarch-platform-images.md) | arm64対応は1クラスタ=1アーキテクチャとし、自前イメージだけをマルチアーキにする | accepted | 2026-11-25 |
| [0145](0145-oci-test-environment-tls-termination-and-cross-cluster-trust.md) | クラウド検証環境のTLS終端はノードのCaddy(HTTP-01)、クラスタ間の信頼は私設CAをファイルで配る | accepted | 2026-11-25 |
| [0146](0146-cluster-capacity-two-lines-standby-clusters-and-node-autoscaling.md) | クラスタの容量は「配置を止める線」と「予約を拒否する線」に分け、予備クラスタを先に用意して自動で切り替える。ノードの自動増減は使える環境だけで有効にする | accepted | 2026-11-28 |
| [0147](0147-create-and-join-workload-clusters-from-the-operator-side-cli.md) | ワークロードクラスタの作成と接続は、運用者の側で実行するコマンドで行う。公式に作成する構成は1つに絞り、Platformの再起動は接続の段階に限る | accepted | 2026-11-28 |
| [0148](0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md) | Storageはセル（SeaweedFS 1式）を増やして水平に伸ばし、Bucketは作成時に1つのセルへ割り当てて動かさない | accepted | 2026-12-05 |
| [0149](0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md) | Storageを別クラスタに置く構成は、Traefik＋サーバーTLSの入り口、VolumeSnapshot、federation、共通の向き先値で作る | accepted | 2026-12-05 |
| [0150](0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md) | テナントNATSを別クラスタに置く構成は、LoadBalancer直の入り口と、同じホスト名のDNS切り替えで作る | accepted | 2026-12-05 |
| [0151](0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md) | ワークロードクラスタのpull-throughキャッシュは、zotのsync（onDemand）とcontainerdミラーで作る | accepted | 2026-12-06 |
| [0152](0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md) | SDKの対応言語は、Functionのランタイムに合わせてTypeScriptとPythonを先に作り、他は需要が確認できてから決める | accepted | 2026-12-06 |
| [0153](0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md) | テナントのSecretは専用の`secret`サービスがPostgresに`pkg/secretbox`で暗号化して持ち、実行時の読み出しはWorkload Identity経由にする | accepted | 2026-12-06 |
| [0154](0154-kv-service-dedicated-valkey-per-kvstore-crd-no-persistence-in-v1.md) | KV Serviceは、`KVStore` CRDごとに専用のValkeyインスタンスを立てる。v1は永続化とHAを持たない（`persistence`はNONEのみ） | accepted | 2026-12-06 |
| [0155](0155-agents-are-primary-users-of-tenant-services.md) | テナント向けサービスは、AIエージェントを主な利用者として設計する | accepted | 2026-12-13 |
| [0156](0156-config-reads-secret-values-on-the-users-behalf-over-an-internal-rpc.md) | configは、利用者の代わりに内部RPCでSecretの値を読み、MCPからも`secret_refs`を指定できるようにする | accepted | 2026-12-13 |
| [0157](0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md) | 作業単位（Task）はProject Serviceのリソースにし、期限で自分が作ったものを片付ける | accepted | 2026-12-13 |
| [0158](0158-ephemeral-data-goes-to-valkey-and-shared-instances-separate-each-service.md) | 一時的なデータはValkeyに置き、共有するインスタンスはサービスごとに分離できる形にする | accepted | 2026-12-13 |
| [0159](0159-ai-analysis-and-design-are-started-and-read-as-runs.md) | AIの原因分析と構成設計は、実行を開始してから`GetAiRun`で結果を読む。結果だけをValkeyに1時間置く | accepted | 2026-12-13 |
| [0160](0160-mcp-tool-discovery-is-left-to-the-client.md) | MCPのツールの探し方はクライアントのツール検索に任せ、サーバーは全ツールを返す | accepted | 2026-12-13 |
| [0161](0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md) | エージェントの作業場所は、通信を既定で全て止めたgVisorのPodとし、Kubernetesのexecで操作する | accepted | 2026-12-13 |
| [0162](0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md) | MCPの呼び出しは、ForwardAuthで利用者とクライアントの組ごとに頻度を制限する | accepted | 2026-12-14 |
| [0163](0163-signed-in-applications-are-opened-in-a-browser-through-a-local-cli-proxy.md) | 認証ありのアプリは、CLIのローカル中継（`applications proxy`）を通してブラウザで開く | accepted | 2026-12-14 |
| [0164](0164-local-source-is-uploaded-through-a-presigned-url-to-a-build-system-bucket.md) | 手元のコードは、署名付きURLでビルドのシステムバケットに渡してビルドする | accepted | 2026-12-14 |
| [0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md) | エージェントは、minervaの登録窓口でOAuthクライアントを自分で登録し、`client_id`を識別に使う（HydraのDCRは直接公開しない） | accepted | 2026-12-15 |
| [0166](0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md) | デバイス認可はHydra標準のRFC 8628に統一する。CLIは認可にデバイス認可を使い、MCPは人が認可コード、無人はServiceAccountで認証する | accepted | 2026-12-15 |
| [0167](0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md) | 小さいオブジェクト（256KiBまで）は、S3クライアントを持たない利用者のためにStorage ServiceのRPCでも読み書きできる（ADR-0101を一部変更） | accepted | 2026-12-17 |
| [0168](0168-llm-keys-are-not-placed-in-workspaces-and-the-relay-is-deferred.md) | LLMのキーは作業場所に置かない。中継の方式は、使う場面が決まるまで決めない | accepted | 2026-12-17 |
| [0169](0169-removing-an-mcp-client-stops-the-agent.md) | エージェントの即時停止は、MCPクライアントの削除で行う | accepted | 2026-12-17 |
| 0170 | 人の承認が要る操作は、Project Serviceの承認依頼にする（取り下げ、[ADR-0175](0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)。ADRファイルは削除済み、番号は再利用しない） | withdrawn | 2026-12-17 |
| 0171 | エージェントには、開いているTaskとTask所有のEnvironmentの上限をProjectごとに置く（取り下げ、[ADR-0175](0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)。ADRファイルは削除済み、番号は再利用しない） | withdrawn | 2026-12-18 |
| 0172 | Releaseの昇格・巻き戻しと、自分のTaskが所有しないEnvironment・Applicationの削除は、人の承認を要る（取り下げ、[ADR-0175](0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)。ADRファイルは削除済み、番号は再利用しない） | withdrawn | 2026-12-18 |
| [0173](0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md) | 作業場所の設計由来の制約を外し、安全の土台は外さない。最初に`large`プランを足す | accepted | 2026-12-18 |
| [0174](0174-workspace-reaches-only-named-application-ports-in-its-environment.md) | 作業場所は、同じEnvironmentの指定したApplicationのポートにだけ届く（中継もミドルウェアも同じ仕組み。FQDN指定は作らない） | accepted | 2026-12-18 |
| [0175](0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md) | サービスはMCP経由かどうかで挙動を変えず、エージェントの安全はIAMのロールで守る（承認依頼とTask数上限を取り下げ） | accepted | 2026-12-19 |
| [0176](0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md) | 永続ボリューム（Volume）をEnvironmentのリソースとして足し、ApplicationとWorkspaceにマウントする（段階1はRWO、段階2のRWX共有はgVisorのスパイク後） | accepted | 2026-12-19 |
| [0177](0177-worker-applications-may-declare-an-internal-tcp-port.md) | workerのApplicationは、クラスタ内だけのTCPポートを宣言できる（公開はしない） | accepted | 2026-12-19 |
| [0178](0178-connect-go-v2-with-caller-from-call-context.md) | connect-go v2を採用し、呼び出し元は呼び出しの文脈から読む（v1との併存はしない） | accepted | 2026-12-20 |
| [0179](0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md) | WebUIからの作成は`manifest`サービスで行い、登録したテンプレートと貼り付けたマニフェストを同じ経路で適用する | accepted | 2026-12-21 |
| [0180](0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md) | マニフェストはServiceAccount・ロール・RoleBinding・Workload Identityの紐づけを扱い、付与の相手を同じマニフェストで宣言したものに限る | accepted | 2026-12-22 |
| [0181](0181-accept-cross-cluster-permission-probing-and-consent-free-organization-membership.md) | 別クラスタのProjectの権限照会（SEC-010）と、同意なしのOrganization追加（SEC-021）を受容する | accepted | 2026-12-23 |
| [0182](0182-accept-token-issuance-stops-while-iam-admin-is-down.md) | iam-adminの停止中はトークンの発行と更新が止まることを受容する | accepted | 2026-12-23 |
| [0183](0183-accept-plaintext-cli-credentials-and-unsigned-page-tokens.md) | CLIの資格情報の平文保存と、署名の無いページトークンを受容する | accepted | 2026-12-23 |
| [0184](0184-public-names-follow-one-rule.md) | 公開する名前を、種類ごとに1つの規則へ揃える | accepted | 2026-12-25 |
| [0185](0185-one-version-for-the-whole-release.md) | リリースの版をリポジトリ全体で1つにし、最初のタグを v0.1.0 にする | accepted | 2026-12-25 |
| [0186](0186-tracing-is-off-by-default-in-production.md) | 本番の1クラスタの構成では、トレースを既定で無効にする | accepted | 2026-12-26 |
| [0187](0187-agent-orchestrator-polls-github-for-labeled-issues.md) | agent-orchestratorは、印の付いたissueを見に行って自動で始める | accepted | 2026-12-27 |
| [0188](0188-agent-orchestrator-fixes-defects-it-finds-without-being-asked.md) | agent-orchestratorは、自分で見つけた欠陥を印なしで直し始める | accepted | 2026-12-28 |
| [0189](0189-agent-orchestrator-may-also-refactor-unasked.md) | agent-orchestratorは、設定すれば、頼まれていないリファクタリングも提案して行う | accepted | 2026-12-29 |
| [0190](0190-agent-orchestrator-may-run-several-works-at-once.md) | agent-orchestratorは、設定した数まで仕事を同時に動かす | accepted | 2026-12-29 |
| [0191](0191-applications-with-only-rwx-volumes-may-run-several-replicas.md) | ReadWriteManyのVolumeだけをマウントするApplicationは、複数のレプリカで動かせる | accepted | 2026-12-31 |
| [0192](0192-publish-the-sdks-as-v0.md) | Go・TypeScript・PythonのSDKをv0.xとして公開する | proposed | 2027-01-01 |
