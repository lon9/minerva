# Kind スタックに Metering Service を載せる 実装TODO

[kind-stack-database-implementation-todo.md](./kind-stack-database-implementation-todo.md) の続き。`metering-admin` を Kind に導入し、ClickHouse と Prometheus を使った使用量の収集 → 照会を通す。

- 設計の正: [metering-service-implementation-todo.md](./metering-service-implementation-todo.md) / [metering-service-spike-results.md](../spikes/metering-service-spike-results.md)（`avg_over_time` は誤り、空結果の 0 / 欠測の区別、storage コレクタの置き場所）。
- 現状: ClickHouse・Prometheus・kube-state-metrics・database-admin の `usage.enabled` は導入済み。`metering-admin` は chart のみ。
- 範囲外: 課金連携、長期保持の容量実測。

- 方針: 実行基盤・Database と同じ。ホスト実行の goreman（`make dev-*`）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張し、`deploy/helm/` の chart を Kind（`minerva-dev`）に Helm だけで導入する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 各 Phase の共通手順: ①`stack-values/` の values と不変条件テストを RED で書く → ②`releases.tsv` に追記（順序の正。`TestInstallOrder` 等が自動で検査する）→ ③`stack.sh up` で実機導入 → ④実機で見つかった chart の穴を RED→GREEN で直す → ⑤RUNBOOK / `deploy/README.md` を更新。
- 着手前に `kind get clusters` と `free -g` を確認し、空きメモリを各 Phase の完了時に記録する（Phase 0 の実績は空き約 7〜8GB）。メモリが逼迫したら Flagger / zot / Prometheus の保持など既存側を縮める前に、まずユーザーに確認する。

## Phase 0: 土台

- [x] 現状確認（2026-10-30、空きメモリ約 8GB）: 全 Pod Ready、空きメモリ記録。`metering-admin` の `database.*` / `sources` / `hydra` / `authz` の必須値と、Prometheus の scrape 先（kube-state-metrics、cloudnative-pg、storage）を chart と設計 doc から洗い出す
- [x] `stack-values/metering_test.go` を RED で追加: (a) namespace と導入順（`clickhouse`・`prometheus`・`hydra` より後、`web-console` より前）、(b) `sources` の各アドレスが実在 Service と一致、(c) Hydra クライアント Secret 名が chart 間で一致、(d) 平文の秘密が values に無い

Phase 0 の発見（Phase 1 で直す。いずれも `metering_test.go` が RED で固定している）:

- Metering の DB は ClickHouse ではなく Postgres（`db/metering`、`stack.sh` に `postgres-metering` 済み）。ClickHouse は audit 専用。順序の基準は postgres / hydra / prometheus / traefik / 各 source。
- `Makefile` の `IMAGE_SERVICES` に `metering-admin` が無く、`stack.sh` がイメージを作れない。
- Traefik chart の `operatorServices` と `service-operator-routers.yml` に `metering` が無い（IAM が `metering-operator` 経由でカタログを引けない）。
- `usage-source-routers.yml` の Host（`<x>-usage.traefik.svc.cluster.local`）に対応する Service がどの chart にも無く、名前解決できない。`usageSources` 値と Service テンプレートを Traefik chart に足す。
- Postgres `clientFrom` と Traefik `internalFrom` に `metering` namespace が無い。
- `bootstrap.sh` に metering の SA 登録・カタログ取り込みが無い。
- sources は `<x>-usage.traefik.svc.cluster.local:8001`（internal entryPoint）。

## Phase 1: 導入

- [x] `metering-admin` を `releases.tsv` へ追加し `stack-values/metering-admin.yaml` を作る（2026-10-30。replicas 1、`authz.fallbackAddr`、`audit.*`、sources は internal entryPoint の Host）。Phase 0 の発見（IMAGE_SERVICES、Traefik `operatorServices`/`usageSources`+Service テンプレート、`metering-operator` ルーター、Postgres/Traefik の namespace 許可、`metering-database` Secret）も解消し `metering_test.go` は GREEN。`helm template` の描画も確認。実機導入は Kind クラスタ不在のため未実施
- [x] `bootstrap.sh` に Hydra クライアント登録と信頼済み SA（`metering`）の登録・カタログ取り込みを追加（2026-10-30、`bash -n` のみ。実行は実機で確認）
- [x] Traefik の内部 entryPoint と NetworkPolicy を実機で確認（2026-10-30）。`stack.sh up` → migration 成功 → `bootstrap.sh` 後に metering-admin が Ready、5 source の `ListSupportedMeters` が internal entryPoint 経由で通りエラーなし、`metering` カタログ取り込み成功。bootstrap 前は `invalid_client`（プレースホルダ資格情報）が出るのは想定どおり。空きメモリ約 8GB

## Phase 2: 通しの実機確認

- [x] Project 作成 → Application / Database / Bucket を作る → Prometheus の使用量ルールが値を返す → metering-admin が収集して Postgres（`usage_samples` → `usage_hourly`）に入る。2026-10-30: 既存 Project（demo / samples）で registry_storage が 21:00 台に complete=true で集計されるところまで確認（Prometheus の `paas-project-usage` ルールは全て ok）。Application の compute_cpu / compute_memory は workloadobs が「usage rules did not run for enough of the period」で未集計のため、新規 Project で Application を作った通しは未確認。2026-10-30 続き: 新規 Project `meterpath`（62e72132-…）に Environment と Application（`nginxinc/nginx-unprivileged`、`--existing-image` で Build 省略、port 8080）を作り Release を promote して Pod Running まで確認。Prometheus は `paas:project_cpu_requests_cores`=0.05 / `paas:project_memory_requests_bytes`=64MiB を `service="application"` で返す。`usage_samples` に入るのはスナップショット系 3 meter（registry/database/object storage）のみで、compute 系は毎時の `Sync` 集計で `usage_hourly` に入る設計のため、サンプル 0 件は想定どおり。起動が 22:34Z と時間途中なので 22 時台は不完全になり得る。2026-10-30 確認: `usage get --project 62e72132-… --granularity hour` に compute_cpu / compute_memory が出た（22 時台 75 core_seconds = 0.05×1500s の部分値、23 時台以降は 180 core_seconds / 0.063 GiB-hours で complete=true）。10:00Z だけ未計上だが、workloadobs が `resolve organization: project has no organization` で失敗中のため（`collector.go` は組織未解決の時間を late window 3h 内は書かず再試行し、14:00Z に確定して gap 行を閉じる設計）。罠: `registry.k8s.io` は allowedImageRegistries 外、root 実行イメージ（nginx）は runAsNonRoot で CreateContainerConfigError。Project の `application` / `build` / `release` サービスは `project services enable` が必要
- [x] CLI から使用量を照会できる（2026-10-30、`minerva usage get` / `usage meters`）。complete な期間は数量、欠測は `missing` + COMPLETE=false で 0 と区別されて返る。SDK 経由も確認済み（`Metering.ListMeters` が 6 件、`GetProjectUsage` が CLI と同じ値）
- [x] Operator 向けの照会（Phase 6 相当）が Kind でも通る。`minerva-operator metering collector-status` は 8001 経由で通る（2026-10-30）。`usage-across-projects --meter compute_cpu` も通り、Project 別に順位付けされて返る（meterpath=255、INCOMPLETE_HOURS=0。2026-10-30 確認）
- [x] 収集の停止・再開、リーダー選出（2026-10-30）。replicas 2 でアドバイザリロック（`objid=7800001`）の保持者は 1 Pod のみ、リーダー Pod を削除すると新 Pod が引き継ぎ、重複サンプル 0 件・集計済み hourly の合計も不変。replicas 0 で約 11 分止めるとサンプルは増えず（13 件のまま）、1 に戻すと即再開（17 件）。止めた間の空白に 0 は書かれない
- [x] database-admin の `usage` ルート到達確認（2026-10-30、`database_storage` が `usage meters` に出て、サンプルも `usage_samples` に入る）

## 完了後

- [x] `e2e/devcluster` に通しのテストを追加できる箇所は追加（2026-10-30、追加なしと判断）。Prometheus の使用量ルールは既存の `usage_rules_test.go` が検証済み。metering-admin の gRPC は Hydra トークンが要り、devcluster は Kubernetes API 直叩きの層で認証経路を持たないため、収集→照会の通しは Phase 2 の CLI 実機確認で代替する
- [x] `docs/guides/RUNBOOK.md` に Metering 節を追加、`helm-core-services-implementation-todo.md` に検証結果を記録（2026-10-30）。`deploy/README.md` は個別サービスの記述が無いため変更なし
