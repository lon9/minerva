# OpenTelemetry計装 実装TODOリスト

[observability-design.md](../design/observability-design.md)の実装フェーズ分割。各フェーズは独立してマージ可能な単位を目安にする。

## Phase 0: `pkg/observability`基盤 【design doc 3章】 ✅ 2026-09-15

- [x] go.mod: `go.opentelemetry.io/otel`、`go.opentelemetry.io/otel/sdk`、`go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc`、`go.opentelemetry.io/otel/exporters/prometheus`を追加
- [x] `pkg/observability.Init(ctx, Config) (shutdown, error)`: Resource/Propagator/TracerProvider/MeterProviderのセットアップ
- [x] `OTEL_EXPORTER_OTLP_ENDPOINT`未設定時にno-op TracerProviderへフォールバックする分岐
- [x] `pkg/observability.WrapSlogHandler`（trace_id/span_id相関、11章）
- [x] ユニットテスト: `go.opentelemetry.io/otel/sdk/trace/tracetest`の`InMemoryExporter`でスパン生成を検証、`sdkmetric.NewManualReader`でメトリクス生成を検証（`pkg/...`層なので外部依存なしで完結、AGENTS.mdのテスト階層に従う）

## Phase 1: gRPC/Connectの計装 【design doc 4, 5章】 ✅ 2026-09-15

- [x] go.mod: `go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc`、`connectrpc.com/otelconnect`
- [x] `pkg/authz/client.go`の`Dial`にクライアント側StatsHandlerを追加
- [x] `cmd/iam-authz`: gRPCサーバーにサーバー側StatsHandler追加
- [x] `cmd/iam-nodeagent`: サーバー側StatsHandler + バックエンドクライアントのクライアント側StatsHandler追加
- [x] `cmd/iam-admin`: `IamAdminService`/`IamPlatformAdminService`両ハンドラに`otelconnect.NewInterceptor()`追加（内部専用側は`WithTrustRemote()`）
- [x] `cmd/project-admin`: 同様に追加。加えて、design docの4章表には載っていない`ServiceOperatorService`（ADR-0029、`cmd/iam-admin`の`IamPlatformAdminService`と同じ内部専用ハンドラ）にも同じ`otelconnect.NewInterceptor(otelconnect.WithTrustRemote())`を追加した — ここを素通りにすると`EnableService`系のサービス間呼び出しでトレースが途切れるため、Phase 1の目的（1リクエスト=1トレース）に照らして計装対象に含めるのが妥当と判断
- [x] （チェックリスト外だが本チェックリスト最後の検証項目に必須）各`cmd/*/main.go`の`run()`冒頭で`pkg/observability.Init`を呼ぶよう追加。新設の`pkg/observability.BuildInfoVersion()`（`runtime/debug.ReadBuildInfo()`のVCS revisionを返す）を`Config.ServiceVersion`に渡す。StatsHandler/Interceptorを付けるだけでは`otel.GetTracerProvider()`がSDKのデフォルトno-opのままで実際にはスパンが作られず、直後の検証項目が原理的に満たせないため追加した
- [x] 既存の統合テスト（`e2e/...`）で1リクエストが期待通り複数スパンに分かれることを確認（Node Agent UDS経由・フォールバック経由の両方）— 既存テストにこの経路（`pkg/authz.Dial` → Node Agent → IAM Authz のフルチェーン）を検証するものがなかったため、`e2e/observability_trace_propagation_test.go`を新設

## Phase 2: DB/Valkeyの計装 【design doc 6章】 ✅ 2026-09-15

- [x] go.mod: `github.com/exaring/otelpgx`
- [x] `cmd/iam-authz`・`cmd/iam-admin`・`cmd/project-admin`の`poolCfg.ConnConfig.Tracer = otelpgx.NewTracer()`（クエリパラメータは含めない）— 各サービスに`newPoolConfig(databaseURL string, maxConns int32) (*pgxpool.Config, error)`を切り出し、そこに集約した
- [x] `cmd/iam-authz`・`cmd/iam-admin`の`valkey.NewClient` → `valkey-go/valkeyotel.NewClient`への置き換え — `newValkeyClient(opt valkey.ClientOption) (valkey.Client, error)`として切り出し。`cmd/project-admin`はValkeyを使用していない（設計doc 6章の「3サービスとも」は実態と異なる）ため対象外

## Phase 3: HTTPの計装 【design doc 4, 7章】 ✅ 2026-09-16

- [x] go.mod: `go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp`（既にindirectで存在していたため`cmd/iam-authz`・`cmd/iam-admin`が直接importするよう`go mod tidy`で昇格）
- [x] `cmd/iam-authz`のForwardAuthハンドラを`otelhttp.NewHandler`でラップ — `serveHTTP`のmux構築を`newHTTPHandler(verifier)`として切り出し、`/forwardauth`のみを個別にラップ（`/metrics`はスクレイプ自体をトレース対象にしないため素通し）
- [x] `cmd/iam-admin`の素の`http.ServeMux`（login/consent/logout/token-hook/device-*）を`otelhttp.NewHandler`でラップ — `wrapHTTPHandler(mux)`として切り出し、mux全体（`adminServicePath`のConnectハンドラを含む）をラップ。`platformMux`は対象外（`IamPlatformAdminService`はConnect専用で、既に`otelconnect`で計装済みのため）
- [x] 各サービスに`/metrics`エンドポイント追加 — `pkg/observability.MetricsHandler()`（`promhttp.Handler()`のラッパー、Prometheus exporterが`newMeterProvider`で`prometheus.DefaultRegisterer`に登録済みなのでそのまま配信できる）を新設し、`iam-authz`/`iam-admin`/`project-admin`は既存muxに追加、`iam-nodeagent`（gRPC over UDSのみでHTTPリスナーが元々ない）は`MetricsAddr`（`IAM_NODEAGENT_METRICS_ADDR`、デフォルト`:8085`）で新規リスナーを起動

## Phase 4: カスタムメトリクス 【design doc 8章】 ✅ 2026-09-16

- [x] `minerva.authz.check.duration`（tier別ヒストグラム）を`services/iam/authz`・`services/iam/nodeagent`に追加 — `pkg/observability.RecordAuthzCheckDuration`に一元化（メトリクス名・属性キーが2パッケージ間でズレないように）。`services/iam/authz.Service`は`resolveEffective`がL2ヒット/L3フォールバックのどちらで答えたかを返すようにし、`CheckPermission`/`CheckPermissions`がその都度記録。`services/iam/nodeagent.Server`はL1ヒット時のみ`tier=l1`を記録し、ミス（バックエンド転送）時は記録しない — 転送先の`services/iam/authz`側で同じチェックのl2/l3サンプルが別途記録されるため、ここでも記録すると二重計上になる
- [x] `minerva.authz.client.backend`（uds/fallbackカウンタ）を`pkg/authz.Dial`周りに追加 — `pkg/observability.RecordAuthzClientBackend`として同じく`pkg/observability`に集約

## Phase 5: ログ相関 【design doc 11章】 ✅ 2026-09-16

- [x] 各`cmd/*/main.go`を`log` → `log/slog`（`WrapSlogHandler`適用）へ段階的に移行（サービス単位でよい、一括移行しない）— `iam-authz`/`iam-admin`/`iam-nodeagent`/`project-admin`の4サービス全てに`newLogger(io.Writer) *slog.Logger`を追加し、`run()`内の`log.Printf`/`log.Fatalf`を置き換え。`cmd/mcp-adapter`は対象外（14章「CLI/SDK・MCP Adapterのクライアント側スパン生成」で先送り済みで、そもそもPhase 1-4の計装対象にも入っていない）
- [x] リクエストスコープの`ctx`に principal_id 等を積む既存箇所があれば、trace_idと同じ`ctx`経由の仕組みに合流させる — リポジトリ全体を`context.WithValue`で検索したが0件。principal_idは`X-Minerva-Principal-Id`ヘッダーから`callerPrincipalID(req)`でRPC毎に解決され、素の関数引数として渡されているだけで`ctx`には積まれていないため、本チェックリスト項目は対象コードなし（no-op）と判断した。副次的に、`services/iam/admin/hydralogin.CallbackHandler`のbootstrap-operator登録失敗ログ（design doc 10.4）だけは`r.Context()`を持つ既存箇所だったため、`Logger *slog.Logger`フィールドを追加し`ErrorContext`経由に変更した

## Phase 6: Traefik (Edge) 【design doc 7章】 ✅ (1項目目のみ) 2026-09-16

- [x] `deploy/dev/traefik/local/*.yml`にOTLPトレーシング/メトリクス設定を追加 — design doc 7章のサンプルの通りには実装できなかった: `tracing:`/`metrics:`はTraefikの**静的設定**であり、`deploy/dev/traefik/local/*.yml`は`--providers.file.directory`で読み込まれる**動的設定**専用のディレクトリのため、そこに書いても効かない。加えて実機検証の結果、Traefikは`--configfile=`指定時に他のCLIフラグ（`--entrypoints.*`等）を無視することが判明したため、`entryPoints`/`providers.file`/`tracing`/`metrics`を`deploy/dev/traefik/local/traefik-static.yml`に一本化し、`Procfile`を`--configfile=deploy/dev/traefik/local/traefik-static.yml`に変更した
- [ ] 本番Helm/IngressRoute設定への反映は、Project Service等のHelmチャート整備トラックと合わせて別途

## Phase 7: ローカル開発環境 【design doc 12章】 ✅ 2026-09-16

- [x] `docker-compose.yml`に`observability` profile（`otel-collector` + `jaeger`）を追加 — `otel/opentelemetry-collector-contrib:0.113.0`と`jaegertracing/all-in-one:2.1.0`（ADR-0040の通りJaeger v2、OTLPをネイティブに受け付けるため`jaeger`エクスポータは不要）。両方`profiles: ["observability"]`のみで`scripts/dev-up.sh`/`make dev-up`はPostgres/Valkey/Hydraをサービス名指定で起動するため影響なし
- [x] `deploy/dev/compose/otel-collector/local-config.yaml`（receivers: otlp、exporters: otlp/jaeger + debug、batchプロセッサ）— メトリクスは既存の`/metrics`スクレイプ（Phase 3、Prometheus pull型）と別経路のため、Traefikの`metrics.otlp`push分のみ受け皿としてdebugエクスポータに流す（実バックエンドへの永続化はPhase 8のCollector本番デプロイの範囲）
- [x] README.md/RUNBOOK.mdに「トレースを見たい場合のみ`docker compose --profile observability up`」を追記。ついでにRUNBOOK.mdの冒頭scope noteがPhase 0-6実装後も「no code implements them」のままだったため実態に合わせて修正した

## Phase 8: Collectorの本番デプロイ 【ADR-0039、ADR-0040】(5/6項目) 2026-09-16

- [x] Phase 7の計装オン/オフでのローカルベンチマーク（p50/p99レイテンシ・メモリ使用量の比較）を取り、著しい劣化がないことを確認してから本番投入する — 2026-09-16実施。CheckPermissionを対象に5000リクエスト/10 goroutines、baseline（OTEL_EXPORTER_OTLP_ENDPOINT未設定）vs instrumented（同変数設定）で比較。結果: P50/P99/Mean共に±1%以内、メモリオーバーヘッド約7.8MB。本番展開に支障なし
- [x] `deploy/helm/otel-collector`チャート（Deployment、2レプリカ、Service）— ADR-0039通り中央Deployment（DaemonSetではない）。`deploy/dev/compose/otel-collector/local-config.yaml`（Phase 7）と同じreceiver/processor構成を踏襲しつつ、ローカル開発専用の`debug`エクスポータとメトリクスパイプライン（本番でOTLPメトリクスを送る送信元がまだ存在しないため）は含めない
- [x] `deploy/helm/jaeger`チャート（all-in-one、Badgerストレージ、PersistentVolume）— ADR-0040通りBadgerストレージを採用しつつ、Phase 7のローカルdocker-compose（`jaeger`イメージのデフォルト設定のまま）とは異なり、`PersistentVolumeClaim`にマウントした`ephemeral: false`のBadgerディレクトリを明示的に設定した（再起動でトレースが消えないようにするのが本番用チャートの存在意義のため）。Badgerが単一プロセスにしかスケールしない制約（ADR-0040 Negative）上、`replicaCount`をvaluesに公開せず`replicas: 1`を固定にしている
- [x] Collectorのtraces exporterをJaeger（OTLP direct ingestion）宛に設定 — `deploy/helm/otel-collector`の`exporters.otlp/jaeger.endpoint`は`values.jaeger.endpoint`（デフォルト`jaeger:4317`、`deploy/helm/jaeger`チャートのService名と一致させる想定）から設定可能
- [x] メトリクスバックエンド（Prometheus、design doc 1章/10章で確定済み）— それまでPhase 3で各サービスに追加した`/metrics`をスクレイプするPrometheusサーバー自体が存在しなかったギャップを解消。ローカル開発は`docker-compose.yml`の`observability`プロファイルに`prometheus`サービス（`prom/prometheus:v3.14.0`）を追加し、`deploy/dev/compose/prometheus/local-config.yaml`で`host.docker.internal`経由に各サービスをスクレイプ（Go各サービスはホストプロセスとして動くため）。本番向けは`deploy/helm/prometheus`チャート（Deployment/Service/PersistentVolumeClaim/ConfigMap）をjaegerチャートと同じ構成で新設 — TSDBはBadgerと同様に単一プロセス制約があるためreplicaは1固定。`values.scrapeTargets`のデフォルトは`deploy/helm/traefik/dynamic/routers.yml`/`middlewares.yml`が既に採用している`<service>.<namespace>.svc.cluster.local`命名規則を踏襲しているが、iam-authz/iam-admin/project-admin/iam-nodeagentはまだ自分のHelmチャートを持たない（次項参照）ため暫定値である旨を`values.yaml`にコメントで明記
- [ ] 本番Kubernetes環境へのHelmチャート展開 — 要Kubernetes access。ローカルベンチマーク完了、性能上支障なし。加えてiam-authz/iam-admin/project-admin自体の本番Helmチャートも未着手（上記Prometheusチャートの`scrapeTargets`が暫定値である理由）。本番rolloutは別セッション（k8s到達可能なクラスタへのアクセス必須）
- [x] Podアノテーションによるスクレイプ（`annotated-pods`ジョブ）— 2026-11-03。`/metrics`を出すのに`scrapeTargets`/Pod SDで拾えていないサービスが約20あり、`up`に出ず`ScrapeTargetDown`（`rules/target-down-alerts.yml`）も効かなかった。`paas.dev/scrape: "true"`と`paas.dev/scrape-port`を持つ（`prometheus.io/*`は使わない: cert-manager/Traefik/Flagger/Ciliumが既に付けており、kindの実機確認でkeepMetricsを迂回して二重に拾うことが分かった）RunningなPodを`job`=appラベルで拾う汎用ジョブを`deploy/helm/prometheus`に追加し（`annotatedPods.enabled`、既定on）、28のDeploymentのPodテンプレートにアノテーションを付けた（application-webhook/workload-authは元から`/metrics`を出していた。mcp-adapterは公開リスナーに載せず専用の`MCP_ADAPTER_METRICS_ADDR`（既定:8445、`metrics`ポート）を足し、NetworkPolicyもPrometheusにmetricsポートだけ許す）。`*-admin`はテナントHTTP listener、controller/workerは専用metricsポート、registry-adminはinternal(operator)ポート、function-trigger-dispatcherは`FUNCTION_TRIGGER_DISPATCHER_METRICS_ADDR`（既定`:8117`、chartは`dispatcher.metricsPort`）の専用リスナー（定数`defaultMetricsAddr`だけがあってリスナーが無かったため、`stack.sh up`の全体確認でdownとして見つかり実装した）。静的ターゲットだったiam-authz/iam-admin/project-admin/application-admin/routing-admin/metering-adminもannotationへ移した（未導入のサービスが常に`up == 0`になる誤報を避け、Serviceが選ぶ1レプリカではなく全レプリカを拾うため）。静的に残すのはkeepMetricsが要るか、minerva Podでないもの（cert-manager/traefik/kube-state-metrics/victorialogs）だけ。etcdは専用の`etcd.enabled`（既定off、`etcd.target`）に分けた: kubeadmのetcdはloopback限定・マネージドCPでは隠れるため、既定のターゲットは存在せず常にdownになる。到達可能にした環境でだけonにする。database-admin/organization-admin/application-adminのNetworkPolicyに`networkPolicy.prometheusNamespace`（テナントportのみ）を追加し、kindのstack-valuesで`traefikNamespace`を設定するreleaseは必ず`prometheusNamespace: monitoring`も設定する（kindのCiliumはNetworkPolicyを強制するため、許可が無いとスクレイプがtimeoutしてScrapeTargetDownが誤報する。mcp-adapterで実機確認）。併せて、Runningにならない（Pending/ImagePullBackOff/Unschedulable）Podはターゲットが存在せず`ScrapeTargetDown`で拾えないため、`DeploymentReplicasUnavailable`（`kube_deployment_status_replicas_unavailable > 0`が10分）を同ルールファイルに追加した。意図的な0レプリカでは0のままなので鳴らない。kube-state-metricsのmetricAllowlistにも同系列を足した（kindの実機確認で、allowlist未追加のため系列が出ないことが分かった）。系列はenv-*のテナントnamespaceをdropし（ADR-0099 4.）、`dropSeries`はリストにした。アラートの宛先は設けない（Alertmanager未配線、2026-11-03決定）: ADR-0041どおりPrometheusのAlertsページで見る運用で、通知が要るようになったら受信先を配線する。対象外: `make dev`（ホスト実行）のプロセス（composeのPrometheusは静的5件のままルール未読込）、database-backup-credentials（metrics無効）、`/metrics`を出さない2プロセス: function-invoker（CronJobの一回限りの実行でスクレイプ対象にならない）、registry-s3-credentials（zotのloopback限定・認可なしの資格情報サイドカー、ADR-0093。Pod IPにmetricsを開くと攻撃面が増えるため足さず、zot PodはDeploymentReplicasUnavailableで見る）

## 未着手のまま先送りする事項（design doc 14章）

- OTel Logs SDK/OTLP経由のログ送信
- Web Console（ブラウザ）RUM計装
- CLI/SDK・MCP Adapterのクライアント側スパン生成
- 本番`resourcedetection`プロセッサ導入

## Architecture Review由来の未完了項目（索引）

正本は [`docs/todo/review-followup-implementation-todo.md`](review-followup-implementation-todo.md)。状態はそちらで管理し、ここは本書の範囲に当たる未完了項目への索引（2026-11-21、DOC-05）。本書の既存の項目は変更していない。

- OPS-04 アラートの配信先とControl Planeのログ集約
- TST-12 上流コンポーネント停止時の挙動（Flagger・Prometheus停止中のロールアウト、iam-admin停止の連鎖、Pod kill）
