# Kind スタックに 可観測性（OTel Collector / Jaeger） を載せる 実装TODO

`otel-collector` と `jaeger` を Kind に導入し、サービスのトレースを Jaeger で見られるようにする。

- 設計の正: Observability Phase 0-8 は完了（実 k8s クラスタへの Helm 展開が残り、が本件に当たる）。`otlpEndpoint` は各 chart に既にある。
- 現状: `prometheus` は導入済み。`otel-collector`（replicas 2、`jaeger` 転送）と `jaeger`（persistence 設定あり）は未導入。
- 注意: OTel のグローバル MeterProvider 再委譲は初回のみの罠がある（メモリ参照）。メモリ消費を増やすのでこの Phase は最後に行う。

- 方針: 実行基盤・Database と同じ。ホスト実行の goreman（`make dev-*`）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張し、`deploy/helm/` の chart を Kind（`minerva-dev`）に Helm だけで導入する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 各 Phase の共通手順: ①`stack-values/` の values と不変条件テストを RED で書く → ②`releases.tsv` に追記（順序の正。`TestInstallOrder` 等が自動で検査する）→ ③`stack.sh up` で実機導入 → ④実機で見つかった chart の穴を RED→GREEN で直す → ⑤RUNBOOK / `deploy/README.md` を更新。
- 着手前に `kind get clusters` と `free -g` を確認し、空きメモリを各 Phase の完了時に記録する（Phase 0 の実績は空き約 7〜8GB）。メモリが逼迫したら Flagger / zot / Prometheus の保持など既存側を縮める前に、まずユーザーに確認する。

## Phase 0: 土台

- [x] 現状確認: 空きメモリ記録。Jaeger の storage（Kind は in-memory か小さい PVC）と保持を決める（2026-10-30。導入前後とも空き約 7GB。Badger を 1Gi の PVC に置く。保持は chart 既定のまま、Kind では TTL を足さない）
- [x] `stack-values/observability_test.go` を RED で追加: 導入順（`jaeger` → `otel-collector` → 各サービス）、各サービスの `otlpEndpoint` が collector の Service と一致、collector → jaeger のアドレス一致

## Phase 1: 導入

- [x] `jaeger` と `otel-collector` を `releases.tsv` へ（Kind は replicas 1、2026-10-30）。NetworkPolicy は不要と判断: 各サービスの NetworkPolicy は ingress のみで egress は制限されず、monitoring に default-deny も無い
  - 2026-12-26に変更: どちらも認証が無く、制限の無いPodから届いたので、chartにNetworkPolicyを足した。`otel-collector` は送り元のNamespaceを列挙する。漏れは `stack-values/observability_policy_test.go` が見つける
- [x] 各 chart の `otlpEndpoint` を collector に向ける（2026-10-30）。values には書かず、`stack.sh` の `OTLP_ENDPOINT` を `values.yaml` に `otlpEndpoint:` を持つ chart へ `--set-string` で渡す。Deployment 28 個に反映、全て Ready

## Phase 2: 通しの実機確認

- [x] Project 作成で、サービス → IAM authz をまたぐ 1 本のトレースが Jaeger に出る（2026-10-30。project-admin / iam-admin / iam-authz / organization-admin / notification-worker の 5 サービス、12 スパン）。Traefik のスパンは Phase 3 で対応
- [x] サービスメトリクスが Prometheus に出る（2026-10-30。iam-admin / iam-authz / project-admin / metering-admin / routing-admin / traefik などの job が up。ベンチマークでの再比較はしていない）（Phase 8 のベンチマークで劣化なしの結果と矛盾しない）
- [x] collector を落としてもサービスの API が失敗しない（2026-10-30。replicas 0 で `project create` が成功、その後 1 に戻した）（テレメトリ送信はベストエフォート）
- [x] Jaeger の UI への到達手順（port-forward）を RUNBOOK に書く（Jaeger v2 の API は `/api/v3`）

## Phase 3: Traefik のスパン

- [x] `stack-values/traefik.yaml` に `traefik.tracing.otlp.grpc`（collector の Service、insecure）を追加（2026-10-30。RED は `TestTraefikExportsTracesToTheCollector`）。実機で Jaeger に service `traefik` が出ることを確認。サブチャートの値のみで chart 自体の変更は不要
- [x] Traefik → バックエンドのトレース伝播を確認（2026-10-30。Jaeger v3 API で直近 5 分の trace を集計し、認証済みリクエストの trace に `traefik` と `iam-admin` / `iam-authz` / `project-admin`（別 trace では `storage-admin`）のスパンが同一 trace ID で並ぶことを確認。401 の trace は Traefik のスパンのみ）

## Phase 4: 既定で停止（2026-12-25）

- [x] Kind では `jaeger` と `otel-collector` を既定で入れない。`DEV_TRACING=1 stack.sh up` の時だけ導入し、各サービスと Traefik の送信も有効にする（RED は `tracing_switch_test.go`）。理由は平常時で約 500MB を使うこと。`releases.tsv` と values は本番用の生成にも使うので変えない

## 完了後

- [x] `RUNBOOK.md` 更新。`deploy/README.md` と `helm-core-services-implementation-todo.md` は Kind の記述が無いため対象外
