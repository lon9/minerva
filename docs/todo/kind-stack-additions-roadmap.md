# Kind スタック追加の全体ロードマップ

構成と設計の理由は [kind-stack-design.md](../design/kind-stack-design.md) を参照。

[kind-stack-implementation-todo.md](./kind-stack-implementation-todo.md)（コア + 認証）・[kind-stack-exec-platform-implementation-todo.md](./kind-stack-exec-platform-implementation-todo.md)（実行基盤）・[kind-stack-database-implementation-todo.md](./kind-stack-database-implementation-todo.md)（Database）の続きとして、Kind に未導入のサービスを順に載せる。

| 順 | TODO | 理由 |
|---|---|---|
| 1 | [Metering](./kind-stack-metering-implementation-todo.md) | 依存（ClickHouse / Prometheus / kube-state-metrics）が導入済みで最小コスト。Database の持ち越し（usage ルート到達）も解消する |
| 2 | [PubSub](./kind-stack-pubsub-implementation-todo.md) | NATS は導入済み。Function のトリガー検証の前提になる |
| 3 | [Routing](./kind-stack-routing-implementation-todo.md) | Traefik / cert-manager は導入済み。Function のカスタムドメインの前提になる |
| 4 | [Function](./kind-stack-function-implementation-todo.md)（private リポジトリ含む） | Knative 導入でメモリ増が最大。PubSub / Routing の後に検証できる範囲が広がる |
| 5 | [可観測性](./kind-stack-observability-implementation-todo.md) | メモリを追加で消費するため最後 |

- 各 Phase 完了ごとに空きメモリを記録する。Function 着手前（Phase 0）にメモリ可否を判断する。
- 本番相当の Helm 配線の穴（Postgres バックアップ、NATS の認証・TLS、SeaweedFS の冗長構成）は、Kind 上での検証に意味が薄いため本ロードマップの範囲外。
- 1 つの TODO が完了するたびに、このファイルの表と、各 TODO の「対象外」の記述（既存 3 本が Function / Metering / PubSub / Routing を対象外としている行）を更新する。
