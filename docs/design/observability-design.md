# OpenTelemetry計装設計

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 7章「横断的関心事」で名前だけ挙げられていた「gRPCインターセプタでOpenTelemetryトレーシング、Prometheusメトリクス、構造化ログ（slog/zap）」を、実際にどう実装するかの詳細設計。[RUNBOOK.md](../guides/RUNBOOK.md) が明記する通り、現時点ではコードは一切存在しない（`grpc.NewServer()`・`http.Server`はいずれもインターセプタ/ミドルウェアなしの素の状態、ログは`log.Printf`のみ）。本ドキュメントはゼロから導入するための設計であり、対象は本リポジトリの既存実装（IAM Admin/Authz/Node Agent、Project Admin、MCP Adapter、Traefik、Postgres/Valkeyアクセス）に限る。Web Console（ブラウザ）側のRUM計装、CLI/SDKクライアント側のトレース生成は14章の通り対象外（将来課題）。

## 1. スコープ方針

| 対象 | 方針 |
|---|---|
| トレース | OTel Tracing SDKを導入し、全gRPC/Connect/HTTPホップと主要なDB/Valkey呼び出しをスパン化する。今回の主対象 |
| メトリクス | OTel Metrics SDK + Prometheus Exporter（pull型）。architecture doc 7章が既にPrometheusを明記済みのため、それに従う |
| ログ | 今回は「structured化 + trace_id/span_id相関」までに留める。ログの実体は引き続き`log/slog`でstdout出力し、OTel Logs SDK/OTLP経由でのログ送信は将来課題とする（11章）。OTel Logs SDKはトレース/メトリクスと比べ成熟度が低く、現状ログ基盤自体（Loki等、architecture doc 5章で「別途ログ基盤」とだけ書かれ未確定）が決まっていないため、今回は「trace_idで後からログとトレースを突き合わせられる」状態を作ることを目標にする |
| バックエンド | 全サービスはOTLPでCollectorへ送る。Collectorの先はトレース=Jaeger（Badgerストレージ、[ADR-0040](../adr/0040-jaeger-as-self-hosted-trace-backend.md)）、メトリクス=Prometheus（architecture doc 7章で既定）を採用する。マネージドサービスは使わず自前ホストのみとする（10章） |

## 2. 全体像

```mermaid
flowchart LR
    subgraph edge["Edge (ADR-0002)"]
        traefik["Traefik<br/>(ネイティブOTel対応)"]
    end
    subgraph svc["Control Plane Services"]
        iamadmin["iam-admin<br/>(Connect)"]
        iamauthz["iam-authz<br/>(gRPC + ForwardAuth HTTP)"]
        nodeagent["iam-nodeagent<br/>(gRPC over UDS, L1)"]
        projectadmin["project-admin<br/>(Connect)"]
    end
    subgraph data["データストア"]
        pg[("Postgres<br/>(pgx)")]
        valkey[("Valkey<br/>(L2)")]
    end
    subgraph obs["Observability"]
        collector["OTel Collector<br/>(Deployment, ADR-0039)"]
        backend[("トレース: Jaeger (ADR-0040)<br/>メトリクス: Prometheus")]
    end

    traefik -- "OTLP" --> collector
    traefik -- ForwardAuth --> iamauthz
    traefik --> iamadmin
    traefik --> projectadmin

    iamadmin -- "pkg/authz: UDS優先" --> nodeagent
    projectadmin -- "pkg/authz: UDS優先" --> nodeagent
    nodeagent -- "gRPC (L1 miss)" --> iamauthz
    iamadmin -. "フォールバック" .-> iamauthz
    projectadmin -. "フォールバック" .-> iamauthz

    iamauthz --> pg
    iamauthz --> valkey
    iamadmin --> pg
    projectadmin --> pg

    iamadmin -- OTLP --> collector
    iamauthz -- OTLP --> collector
    nodeagent -- OTLP --> collector
    projectadmin -- OTLP --> collector
    collector --> backend
```

なお上図は計装を最初に入れた代表的なサービス（IAM/Project）のみを描いている。Organization/Audit/Notification/Application/Build/Release/Storage/Registryなど後続のサービスも同じ`pkg/observability`・OTLP経路に乗る（各`cmd/*/main.go`）。

1リクエスト（例: `project-admin`の`CreateProject`が認可チェックする）が1本のトレースとして繋がるのが目標: `Traefik → project-admin → (pkg/authz経由でNode Agentへ) → Node AgentのL1 → (miss時)iam-authzへ → iam-authzのL2(Valkey)/L3(Postgres)`。UDSを挟んでもトレースは分断されない（5章）。

## 3. `pkg/observability`: 計装の一元化ポイント

architecture doc 6章が`/pkg/`の役割として最初から「認証ミドルウェア、ロギング、トレーシング」を挙げている通り、`pkg/authz`・`pkg/rbac`・`pkg/caller`・`pkg/tokenverify`と同格の新パッケージ`pkg/observability`を新設し、各`cmd/*/main.go`から呼ぶ初期化処理をここに集約する（各サービスがOTel SDKのボイラープレートを個別に書かない）。

```go
package observability

type Config struct {
    ServiceName    string // "iam-admin" 等、バイナリごとに固定値をコードで渡す（envではない）
    ServiceVersion string // debug.ReadBuildInfo()のVCS revisionから自動取得、ldflags注入は不要
}

// Init sets the global TracerProvider/MeterProvider/TextMapPropagator and
// returns a shutdown func each cmd/*/main.go's run() should defer.
func Init(ctx context.Context, cfg Config) (shutdown func(context.Context) error, err error)
```

- **Resource属性**: `service.name`（Config.ServiceNameそのまま）、`service.version`、`service.namespace="minerva"`、`service.instance.id`（`os.Hostname()`、K8s上ではPod名になる）
- **Propagator**: `propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})` をグローバル設定（W3C `traceparent`。Traefikのデフォルトと一致、7章）
- **Trace Exporter**: `go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc`。`otlptracegrpc.New(ctx)`は`OTEL_EXPORTER_OTLP_ENDPOINT`等の標準環境変数を自動で読む（後述の通りサービス独自のprefix付き環境変数にしない）。**`OTEL_EXPORTER_OTLP_ENDPOINT`が未設定の場合はエクスポータを作らずno-op TracerProvider（`trace.NewNoopTracerProvider`相当、SDK自体は`sdktrace.NewTracerProvider`をexporterなしで使う）にフォールバックする** — `make dev`をCollectorなしでも今まで通り高速に起動できるようにするため（12章、リソース最小化方針）
- **Sampler**: `sdktrace.ParentBased(sdktrace.TraceIDRatioBased(ratio))`。`ratio`はOTel標準の`OTEL_TRACES_SAMPLER`/`OTEL_TRACES_SAMPLER_ARG`で制御し、デフォルトは`parentbased_always_on`相当（9章）
- **Metric Reader**: `go.opentelemetry.io/otel/exporters/prometheus`。`sdkmetric.NewMeterProvider(sdkmetric.WithReader(promExporter), sdkmetric.WithResource(res))`。プロセスが持つHTTP muxがあれば`/metrics`に`promhttp.Handler()`相当（Prometheus exporterが自前で`http.Handler`を返す）を生やす。HTTP muxを持たない`iam-nodeagent`（現状gRPCのみ、8.1節参照）には`/metrics`専用の小さなHTTPリスナーを追加する
- **ログ相関用Handler**: `func WrapSlogHandler(next slog.Handler) slog.Handler` — `Handle(ctx, record)`で`trace.SpanContextFromContext(ctx)`が有効なら`trace_id`/`span_id`属性を追加してから`next.Handle`に委譲する薄いラッパー（11章）

環境変数は**サービス固有のprefix（`IAM_ADMIN_*`等）を付けない**、OTel標準の`OTEL_*`をそのまま使う方針とする。理由: これらは「どのCollectorに送るか」「どれだけサンプリングするか」というデプロイ環境全体で共通の値であり、`IAM_ADMIN_HYDRA_CLIENT_ID`のようなサービス固有の秘匿情報とは性質が違う。全サービスに同じ値をK8s ManifestのPod共通envとして配れる方が運用上シンプルで、OTel SDKが標準で対応しているものを車輪の再発明しない。

## 4. サービス別の計装

| サービス | 現在のサーバー実装 | 追加する計装 |
|---|---|---|
| `cmd/iam-authz` | `grpc.NewServer()`（`serveGRPC`） | `grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))` |
| `cmd/iam-authz` | `http.ListenAndServe`（ForwardAuth、`serveHTTP`） | `otelhttp.NewHandler(mux, "forwardauth")`でラップ |
| `cmd/iam-nodeagent` | `grpc.NewServer()`（UDS） | サーバー側は同様に`otelgrpc.NewServerHandler()`。バックエンドへのクライアント接続（`grpc.NewClient(cfg.BackendAddr, ...)`）にも`grpc.WithStatsHandler(otelgrpc.NewClientHandler())`（5章） |
| `cmd/iam-admin` | Connectハンドラ2種（`IamAdminService`公開用/`IamPlatformAdminService`内部専用） | `observability.NewConnectOtelInterceptor`（`otelconnect.NewServerInterceptor`）を両方の`connect.NewServer(...)`（`iamv1connect.RegisterIamAdminServiceHandler` / `RegisterIamPlatformAdminServiceHandler`）に渡す（[ADR-0178](../adr/0178-connect-go-v2-with-caller-from-call-context.md)）。内部専用の`IamPlatformAdminService`側は`otelconnect.WithTrustRemote()`を付与（Traefik内部エントリポイント経由のみ到達可能、ADR-0022） |
| `cmd/iam-admin` | 素の`http.ServeMux`（login/consent/logout/token-hook/device-*） | `otelhttp.NewHandler`でmux全体をラップ |
| `cmd/project-admin` | Connectハンドラ | iam-adminと同様に`NewConnectOtelInterceptor`を`connect.NewServer`に渡す |
| `cmd/mcp-adapter` | MCP transport（stdio/Streamable HTTP） | Phase 1（15章）では対象外。Streamable HTTP転送のハンドラ部分にのみ`otelhttp`を被せることは可能だが、MCPツール呼び出し自体のスパン化はgo-sdk側のフック有無を別途調査してから決める（14章の未確定事項） |
| `pkg/authz.Dial`（全サービス共通クライアント） | `grpc.NewClient`（UDS優先/フォールバック） | `grpc.WithStatsHandler(otelgrpc.NewClientHandler())`をデフォルトdialOptsに追加（5章） |

`otelconnect`は`connectrpc.com/otelconnect`（公式、`connectrpc/otelconnect-go`）を使う。gRPC/gRPC-Webプロトコルで来たリクエストは自動的にgRPCのセマンティック規約で、Connectプロトコルで来たリクエストは自動的にConnectのセマンティック規約でスパンが作られる（プロトコルごとに実装を分ける必要はない）。

## 5. `pkg/authz` / Node Agent: ホットパスとUDS境界でのコンテキスト伝播

認可チェックはシステム内で最も呼び出し頻度が高いホットパス（[iam-service-design.md](./iam-service-design.md) 2章、[ADR-0005](../adr/0005-iam-three-process-separation.md)）であり、L1(Node Agent)/L2(Valkey)/L3(Postgres)の3段キャッシュ（[ADR-0009](../adr/0009-daemonset-over-sidecar-for-l1-cache.md)、[ADR-0011](../adr/0011-two-tier-cache-invalidation.md)）を持つ。ここにトレースを通すことで「このリクエストはL1でヒットしたのか、L2まで行ったのか、L3まで落ちたのか、UDSが使えずフォールバックしたのか（ADR-0012）」が1本のトレースから直接分かるようになる。

**UDS境界は特別扱いが不要**: `otelgrpc`はW3C `traceparent`をgRPCのメタデータ（HTTP/2ヘッダ）に載せて伝播する。gRPC-goの実装上、Unix Domain SocketはTCPと同じHTTP/2フレーミングの上で動く単なる別の`net.Conn`であり、メタデータの伝播経路はトランスポートに依存しない。したがって`pkg/authz.Dial`が「UDS優先、フォールバックはTCP」と経路を切り替えても、呼び出し側が付けたコード（`grpc.WithStatsHandler`をdialOptsに足すだけ）はどちらの経路でも共通で効く。

実装上の変更点（コード上の実ファイル）:

- `pkg/authz/client.go`の`Dial`: `dialOpts := append([]grpc.DialOption{grpc.WithTransportCredentials(...), grpc.WithStatsHandler(otelgrpc.NewClientHandler())}, opts...)` — UDS/フォールバックどちらの`grpc.NewClient`呼び出しも同じ`dialOpts`を使っているため、1箇所の変更で両経路がカバーされる
- `cmd/iam-nodeagent/main.go`の`buildServer`: `backendConn`（Node Agent → IAM Authz）にも同様に`grpc.WithStatsHandler(otelgrpc.NewClientHandler())`、`grpc.NewServer()`に`grpc.StatsHandler(otelgrpc.NewServerHandler())`

これにより`services/iam/nodeagent`のキャッシュ層自体にも軽量なスパン（`nodeagent.cache.get`のような内部スパン、または最低限メトリクスの`cache_tier`属性）を足せば、L1ヒット率をトレースからもメトリクスからも観測できる。

## 6. DB (pgx) / Valkeyの計装

`iam-authz`・`iam-admin`・`project-admin`の3サービスがそれぞれ`pgxpool.ParseConfig` → `pgxpool.NewWithConfig`という同じパターンでPostgres接続を作っている（各`cmd/*/main.go`）。それぞれに1行足すだけで計装できる:

```go
poolCfg.ConnConfig.Tracer = otelpgx.NewTracer()
```

`github.com/exaring/otelpgx`（pgx v5対応、コミュニティメンテだがpgx公式ドキュメントからも参照される定番）を採用する。**`otelpgx.WithIncludeQueryParameters()`は有効化しない**（13章、クエリパラメータにはメールアドレス等のPIIが含まれうる）。

Valkeyも同様、3サービスとも`valkey.NewClient(valkey.ClientOption{...})` → `valkeycompat.NewAdapter(...)`という同じパターン（[ADR-0032](../adr/0032-redis-to-valkey-migration.md)でRedisから移行済み）。`valkey-go`は`valkeyotel`サブパッケージ（`github.com/valkey-io/valkey-go/valkeyotel`）でOTelトレース+コネクションメトリクス（`valkey_dial_*`）+コマンドメトリクス（`valkey_command_duration_seconds`、`valkey_command_errors`）+クライアントサイドキャッシュのhit/missメトリクスを標準提供しているため、`valkey.NewClient`を`valkeyotel.NewClient`に置き換えるだけ（同じ`valkey.Client`インターフェースを返すため、後続の`valkeycompat.NewAdapter`呼び出しは変更不要）。

## 7. Traefik (Edge) の計装

Traefikはv3系でOTLPトレーシング/メトリクスをネイティブサポートしており、追加コード不要で静的設定のみ（[ADR-0002](../adr/0002-traefik-as-edge-gateway.md)を裏切らない: Gatewayを薄く保つ方針のまま計装できる）。`deploy/dev/traefik/local/*.yml`（ローカル開発）・将来の本番Helm設定の両方に以下を追加する:

```yaml
tracing:
  otlp:
    grpc:
      endpoint: "127.0.0.1:4317"   # ローカル: Collectorコンテナ, 本番: k8s Service DNS
      insecure: true
metrics:
  otlp:
    grpc:
      endpoint: "127.0.0.1:4317"
      insecure: true
```

TraefikのForwardAuth呼び出し（`traefikpub → iamauthz`のJWT検証、ADR-0002/0006）はTraefik自身がOTelでスパン化された内部呼び出しとして扱うため、`iam-authz`側の`/forwardauth`ハンドラを`otelhttp`でラップしておけば（4章）、Traefikが発行したtraceparentを引き継いで1本のトレースに繋がる。

## 8. メトリクス設計

`otelgrpc`/`otelconnect`/`otelhttp`はRED相当のメトリクス（リクエスト数・エラー数・レイテンシ分布、`rpc.grpc.status_code`等OTelセマンティック規約準拠の属性付き）を計装なしで自動生成する。個別に定義する必要があるのは、この3段キャッシュ構造(5章)を横断する以下のカスタムメトリクスのみ:

| メトリクス名 | 種別 | 属性 | 目的 |
|---|---|---|---|
| `minerva.authz.check.duration` | Histogram | `tier`(`l1`/`l2`/`l3`), `allowed`(bool) | どの段でレイテンシが出ているか |
| `minerva.authz.client.backend` | Counter | `backend`(`uds`/`fallback`) | ADR-0012のフォールバック発生率を直接観測する。フォールバックが恒常的に発生していればNode Agent側の障害調査に直結する |

`Config/Secrets`等の未実装サービスにも同じ考え方（プロトコル層は自動計装、ドメイン固有の分岐だけ手動計装）を将来適用する。

## 9. サンプリング戦略

現時点（本番デプロイ未着手、[RUNBOOK.md](../guides/RUNBOOK.md)）ではトラフィック量が少なく、構築中の各機能を1リクエスト単位で追えることの価値の方が保存コストより大きい。よって**デフォルトは`parentbased_always_on`（全件サンプリング）**とし、`OTEL_TRACES_SAMPLER`/`OTEL_TRACES_SAMPLER_ARG`という標準環境変数だけでコード変更なしに`parentbased_traceidratio` + 任意の比率へ切り替えられるようにする（3章）。

**Tail-basedサンプリングは今回採用しない**: 1トレース分の全スパンが出揃うまでCollector側でバッファする必要があり、ステートフルで相応のメモリを要求するCollector構成になる。プロジェクトの技術選定基準（使用リソース最小化を前提にコスパを最大化する方針）と現在の規模感に対して過剰であり、トレース量が実際にコスト要因になった時点で再検討する。

## 10. Collectorの配置とトレースバックエンド選定

DaemonSetかDeploymentかは[ADR-0009](../adr/0009-daemonset-over-sidecar-for-l1-cache.md)の前例と一見似た問いに見えるため、独立したADRとして決定を記録する: [ADR-0039](../adr/0039-otel-collector-central-deployment-not-daemonset.md)。結論は中央Deployment（2レプリカ）。

Collectorの先に置くトレースバックエンドは**Jaeger**（ストレージはBadger、単一プロセス構成）を採用する。判断の要点は[ADR-0040](../adr/0040-jaeger-as-self-hosted-trace-backend.md)に記録した通り:

- マネージドサービスは使わず自前ホスト限定で、Grafana Tempo（AGPLv3）・SigNoz（MITコア、ただしClickHouseクラスタが必要）と比較した
- [ADR-0016](../adr/0016-oss-public-cloud-positioning-web-console.md)（OSS配布・セルフホスト型基盤という位置付け）と、[project_minerva_tech_selection_criteria]（リソース最小化）の両方でJaeger（Apache 2.0、単一バイナリ）が最も相性が良い
- メトリクスは対象外（Prometheusで別途確定済み、1章）。SigNozの「3シグナル統合」という強みはこのスコープでは活きないため採用しなかった
- Jaeger all-in-one + Badgerは12章のローカルdev用docker-compose `observability` profileと同一構成を本番でも使える（dev/prod構成差分の最小化）
- Badgerは単一インスタンスに閉じ水平スケールしない。トレース量が増えてディスク/メモリが逼迫した場合、または高可用性が必要になった場合はTempoへの移行を再検討する（ADR-0040 Risks）。Collectorが抽象化層になっているため、移行はCollector設定変更のみで各サービス側の変更は不要

## 11. ログとの相関（現状の`log`パッケージからの移行）

現状は全`cmd/*/main.go`が標準の`log`パッケージ（`log.Printf`/`log.Fatalf`）のみを使っており、architecture doc 7章が名前を挙げている`slog`/`zap`はまだ導入されていない。本設計では**この移行をOTelトレース導入の前提条件にはしない**（トレース/メトリクス自体は`log`のままでも独立して動く）が、trace-log相関を得るには最低限以下が必要:

1. 各サービスが`log/slog`ベースのロガーに切り替える（`slog.NewJSONHandler(os.Stdout, ...)`をベースにする）
2. `pkg/observability.WrapSlogHandler`（3章）でラップし、`context.Context`を受け取るログ呼び出し（`slog.InfoContext(ctx, ...)`等）に統一する
3. gRPC/Connectインターセプタ層で`ctx`にリクエストスコープの属性（principal_id等）を積む場合も、trace_idと同じ`ctx`経由の仕組みに乗せる

既存の`log.Printf`呼び出し全体の置き換えは段階的でよく、[observability-implementation-todo.md](../todo/observability-implementation-todo.md)側でOTel本体の導入とは別フェーズに切り出す。

## 12. ローカル開発環境

`docker-compose.yml`（Postgres/Valkey/Hydraのみを起動する現行方針、AGENTS.mdの通りGoサービス自体はホストプロセス）に、**Compose profile `observability`**（デフォルトでは起動しない、`docker compose --profile observability up`時のみ）として以下を追加する:

```yaml
services:
  otel-collector:
    image: otel/opentelemetry-collector-contrib:<pinned-tag>
    profiles: ["observability"]
    ports: ["4317:4317", "4318:4318"]
    volumes: ["./deploy/dev/compose/otel-collector/local-config.yaml:/etc/otelcol-contrib/config.yaml"]

  jaeger:
    image: jaegertracing/all-in-one:<pinned-tag>
    profiles: ["observability"]
    ports: ["16686:16686"]  # UI
```

`make dev-up`のデフォルト挙動（起動速度・リソース使用量）を変えないことを優先する。Collectorが起動していなくても`pkg/observability.Init`は3章の通りno-opにフォールバックするため、`OTEL_EXPORTER_OTLP_ENDPOINT`を設定しない限り`make dev`は今まで通り動く。

## 13. セキュリティ・PII配慮

- `otelpgx.WithIncludeQueryParameters()`は有効化しない（6章）— SQLパラメータにメールアドレス等のPIIが含まれうる
- `Authorization`ヘッダ/Hydra発行のbearerトークン/JWT本体を、スパン属性・ログ属性のどちらにも決して含めない。`cmd/iam-admin`・`cmd/project-admin`の`insecureOAuth.GetRequestMetadata`が返すトークンや、`hydralogin`パッケージが扱う認可コード等が誤って属性化されないよう、`otelconnect`/`otelgrpc`のデフォルト属性セット（メソッド名・ステータスコード・レイテンシのみ）から意図的に広げない
- Principalのスパン属性は`principal_id`（不透明なID、既存の`X-Minerva-Principal-Id`ヘッダと同じ粒度）に限定し、Userのメールアドレス等は載せない

## 14. 未確定事項

- OTel Logs SDK/OTLP経由でのログ送信への移行タイミング（11章で「今回はtrace_id相関まで」と明示）。ログ集約基盤（Loki等、architecture doc 5章で「別途ログ基盤」とだけ書かれ未確定）が決まった時点で併せて再検討する。なおテナントのワークロードのログ・メトリクスは[workload-observability-design.md](./workload-observability-design.md)で扱い、ログ基盤はVictoriaLogsに決定済み（[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)、対象はテナントNamespaceのみ。コントロールプレーン自身のログ集約の再検討は別問題として残る）
- Web Console（ブラウザ）側のRUM計装、CLI/SDK・MCP Adapterのクライアント側スパン生成（4章で明示的に対象外）
- 本番K8s環境での`resourcedetection`プロセッサ（k8s属性の自動付与）導入時期。Project ServiceのHelmチャート自体が未着手（[project-service-implementation-todo.md](../todo/project-service-implementation-todo.md)）なのと同様、Collectorや各サービスのHelmチャート整備は別トラック

トレース/メトリクスバックエンドは[ADR-0040](../adr/0040-jaeger-as-self-hosted-trace-backend.md)（トレース=Jaeger）と1章（メトリクス=Prometheus）で確定済み（10章）。統一可視化レイヤー（Grafana等）は導入せず、Jaeger UI/Prometheus標準UIをそのまま使う（[ADR-0041](../adr/0041-no-unified-dashboard-use-backend-native-uis.md)）。

## 15. 段階的導入

実装フェーズの詳細は[observability-implementation-todo.md](../todo/observability-implementation-todo.md)を参照。
