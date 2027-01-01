# 追加のパフォーマンステストと性能改善 実装TODOリスト

前回（`perf/iam-authz-checkpermission-loadtest`、PR #13、main へマージ済み）で確立した
「ghz + `pkg/observability/pprof.go` + `scripts/loadtest-seed/` + 計測記録（`*.tdd.md`、のちに git 履歴のみに残した）」の
方法論（単体RPCはghz、サービス横断E2Eはk6）を、他サービスのホットパスに展開する計画。
2026-09-26 に4フェーズ（A〜D）として計画し、A〜Dすべて実測・実装済み。Phase Cのフォローアップ
（バッチ化修正）も同日中に別ブランチで実装済み。

各フェーズは独立したブランチ・PRになっている（下表）。

| Phase | 内容 | ブランチ | PR | 状態 |
|---|---|---|---|---|
| A | project-adminの接続リークバグ修正 | `perf/project-admin-service-operator-dial-cache` | #14 | **mainへマージ済み** |
| B | audit-writer `RecordEvents` 負荷テスト | `perf/audit-writer-recordevents-loadtest` | #15 | **mainへマージ済み** |
| C | notification-worker `PublishEvents` 負荷テスト | `perf/notification-worker-publishevents-n1` | #16 | **mainへマージ済み**（計測のみ。バッチ化修正はフォローアップ参照） |
| C follow-up | notification-worker `PublishEvents` のバッチ化修正 | `perf/notification-worker-publishevents-batch-insert` | #19 | **mainへマージ済み** |
| D | `CreateProject` のk6 E2E負荷テスト | `perf/create-project-e2e-loadtest` | #18 | **mainへマージ済み** |
| C follow-up 2 | notification-worker FanOut側N+1計測（PROJECT scope） | `perf/notification-worker-fanout-checkpermission-loadtest` | #20 | **mainへマージ済み**（計測のみ。修正は下記follow-up 3参照） |
| C follow-up 3 | IAM Authzバルクprincipal版`CheckPermission`追加＋修正 | `perf/iam-authz-checkpermission-for-principals` | #21 | **mainへマージ済み** |
| C follow-up 4 | `FanOutService.FanOut`のper-recipient `Notify`(pg_notify)バッチ化 | `perf/notification-worker-notify-batch` | #27 | **mainへマージ済み**(2026-09-28) |

（2026-09-28確認: #15, #16, #18, #19, #20, #21, #27 全てmainへマージ済み）

## Phase A: project-adminの接続キャッシュ（実装済み）

- [x] `cmd/project-admin/main.go`の`dialServiceOperator`が`CreateProject`のたびに
      `grpc.NewClient`を張り直し、二度と閉じずリークしていた問題を特定
- [x] `cmd/project-admin/service_operator_dial_cache.go`にendpoint単位の接続キャッシュ
      （`serviceOperatorDialCache`）を追加、TDD（RED→GREEN）、`-race`込みで green
- [x] go-reviewerの指摘3件（未追跡バイナリ＋`.gitignore`、並行dialの直列化テスト、
      変数名シャドウ）を対応済み
- [x] `cmd/iam-admin`にも同型の`dialServiceOperator`があるが、呼び出し元が低頻度の
      `InitializeServiceCatalog`のみのためYAGNIで意図的に未修正（対応するなら別タスク）

## Phase B: audit-writer `RecordEvents` 負荷テスト（実装済み・目標クリア）

- [x] `AUDIT_WRITER_PPROF_ENABLED`追加、`scripts/loadtest-seed/auditwriter/main.go`追加
- [x] 実測: defaults で ~56k events/s（目標1万件/sの5.6倍）。`MaxBatchEvents`を100に
      強制した場合のみ ~13.4k events/s に低下（それでも目標クリア）
- [x] **コード修正は不要と判断**
- [x] go-reviewer承認済み（LOWのdocコメントtypoのみ修正）

## Phase C: notification-worker `PublishEvents` 負荷テスト（計測はmainへマージ済み）

- [x] `NOTIFICATION_WORKER_PPROF_ENABLED`追加、`scripts/loadtest-seed/notificationworker/main.go`追加
- [x] N+1を実測で確認: 100件/コールが1件/コールの約73倍のレイテンシ（線形、バッチ化なしの証拠）。
      スループットは~1.4k〜2k events/s（audit-writerの~56k events/sの約1/27）
- [x] 原因特定: `IngestServer.store`が`notificationrepo.Create`（単発INSERT）を
      forループで逐次呼ぶだけでバッチ化が皆無
- [x] 計測（PR #16）はmainへマージ済み。修正はPhase Cフォローアップとして別ブランチで実装
      （下記）

### Phase Cのフォローアップ

- [x] **バッチ化修正の実装**（`perf/notification-worker-publishevents-batch-insert`ブランチ、
      TDDで実装・2026-09-26）: `notificationrepo.EventRepository.Create`（単発INSERT、
      `ErrDuplicateEvent`）を`CreateBatch`に置き換え、`unnest(...)`配列引数 +
      `ON CONFLICT (id) DO NOTHING RETURNING id`で1コール分のイベントを1トランザクション・
      1往復でINSERT。重複判定は返ってきたIDと入力IDの差分（`[]bool`で入力と並行）に変更し、
      同一コール内でIDが重複した場合（先頭だけ実際に格納される）も正しく判定するようにした。
      `services/notification/server.go`の`IngestServer.PublishEvents`はper-eventループを
      `storeAndFanOut`（1回の`CreateBatch`呼び出し＋per-eventの`notifyDirect`/`FanOut`）に置換。
      既存テスト・e2e（`e2e/notification_ingest_to_query_test.go`）は無変更のままpass、
      新規テストで単一`CreateBatch`呼び出しであることを検証済み。ghzでの再計測は未実施
      （元計測の73倍という差が十分な証拠と判断）
- [x] **PROJECT/OPERATOR scopeのFanOut側のN+1は未計測** **（2026-09-28解消、下記項目5・6のとおりscopeによらずO(1)ラウンドトリップと確認）**。今回はPRINCIPAL scopeのみで
      FanOutをno-op化して測定した。`FanOutService.FanOut`もIAM解決＋
      `RecipientRepository.AddRecipients`＋per-recipient `Notify`をper-eventで
      バッチ化なしに呼んでおり、第二のN+1候補として疑わしい。計測には
      `NOTIFICATION_WORKER_IAM_PLATFORM_ADMIN_ADDR`を実際に到達可能なIAM Platform
      Adminルートに配線する必要がある（今回のPRINCIPAL scope計測では未配線のまま）
- [x] **PROJECT scopeのFanOut側N+1計測（2026-09-26完了）**: `make dev`のフル
      スタック（fan-out配線済み）を使い、新規`scripts/loadtest-seed/notificationworkerfanout`
      でIAMのRoleBindingsを直接SQLシードして`CheckPermission`のN+1を計測。
      recipients=1/10/50/100でavg 10.66ms→15.49ms→46.48ms→84.69ms、
      marginal ~0.5-0.8ms/recipientの線形増加を確認（Phase Cと同じN+1の兆候）。
      `RecipientResolver.ResolveProject`のcandidate毎`CheckPermission`呼び出しと
      `FanOutService.FanOut`のrecipient毎`Notify`(pg_notify)呼び出しが原因。
      **今回は修正未実装**: IAM Authzの既存`CheckPermissions`は1principalに対する
      複数permission_keysをバッチ化するRPCで、必要な「複数principalに対する
      1permission_key」の軸のバルクRPCが存在しないため、修正にはproto変更が
      必要な規模の別タスクと判断（Phase Cの計測PR#16→修正PR#19の分割と同型）。
の
      「PROJECT-scope Fan-out Measurement」節

## Phase D: `CreateProject` のk6 E2E負荷テスト（mainへマージ済み）

Organization.CheckMembership → Project.Create → IAM.GrantOwner →
NotificationServiceEnabler と連鎖する`CreateProject`の、Traefik ForwardAuth経由での
E2E負荷テスト。Phase Aの修正（接続キャッシュ）が実際に効くかどうかを検証する基盤。

- [x] `CreateProject`はConnectハンドラ（`services/project/connect_server.go`）なので、
      `k6/http`でConnectのJSONプロトコル（`Content-Type: application/json`、POST）を
      直接叩ける。`k6/net/grpc`は不要。`localhost:8000`の公開entryPointで実行
- [x] `make dev-up` + services起動（iam-authz, iam-nodeagent, iam-admin, organization-admin,
      project-admin, notification-worker, traefik）。`scripts/loadtest-seed/createproject/main.go`で
      Hydra client作成、iam.service_accountsへのSA登録、organization_members挿入、
      トークン生成。k6 setup()で不要（init stageで`open('./token.txt')`で読み込み）
- [x] 5 VUs × 100 iterations、p50/p95/p99レイテンシと成功率に`thresholds`設定。
      baseline (PR #14マージ前): avg=168ms, p95=106ms, p99=5.06s, success=100%
- [x] **PR #14がmainにマージされた後、本ブランチにmainを取り込み、サービス群を
      再ビルド・再起動して同じ負荷テストを2回再実行**。結果: p99が5.06s→285ms→50.98ms
      に劇的改善（avg 168ms→41-52ms、throughput 16.9→96-122 req/s）。PR #14の
      dial cache修正がp99スパイクの原因だったことを実測で確認
- [x] before/after比較表と分析を計測記録に
      記録済み。p99スパイクの根本原因はPR #14で解消済みと判定、pprof調査のfollow-upは不要と結論

## 全体の今後のTODO（優先順位順）

1. ~~PR #18（Phase D）のレビュー・マージ判断~~ → 2026-09-26にmainへマージ済み
   （PR #15 / #16 も同日mainへマージ済み）
2. ~~notification-worker `PublishEvents`のバッチ化修正~~（Phase Cフォローアップ）→
   2026-09-26にTDDで実装完了、PR #19
   mainへマージ済み
3. ~~notification-workerのFanOut側N+1計測（PROJECT scope）~~→ 2026-09-26に計測完了、
   線形N+1を確認。修正は次項目へ分離（Phase Cフォローアップ参照）
4. ~~IAM Authzにバルクprincipal版`CheckPermission`を追加し、
   `RecipientResolver.ResolveProject`のPROJECT scope N+1を解消~~→
   2026-09-26にTDDで実装完了（`perf/iam-authz-checkpermission-for-principals`
   ブランチ）。新RPC`CheckPermissionForPrincipals`（proto変更+`buf generate`）、
   IAM Authz本体・Node Agent（L1キャッシュ転送）・notification-workerの
   `RecipientResolver.ResolveProject`を対応。同一ハーネスで再計測し、
   recipients=10/50/100でavgレイテンシ約23-46%改善（marginal/recipientは
   0.54-0.77ms→0.37-0.41msへ約45-50%減）を確認。`FanOutService.FanOut`の
   per-recipient `Notify`（pg_notify、バッチ形式なし）は今回未対応で残存する
   marginal costの主因と判定
5. ~~**`FanOutService.FanOut`の per-recipient `Notify`（pg_notify）を
   バッチ化**~~→ 2026-09-28にTDDで実装完了
   （`perf/notification-worker-notify-batch`ブランチ、
   PR #27）。新規
   `EventRepository.NotifyBatch`（`unnest(...)`経由で1往復内にN回の
   `pg_notify`を発行）を追加、`FanOutService`は専用の`batchNotifier`
   インターフェース（`NotifyBatch`のみ）に依存する形にして呼び出しを
   ループから単一呼び出しに置換。ghzでの再計測は未実施（フルdevスタック
   +`minerva-operator auth login`のインタラクティブOAuthが非インタラクティブ
   セッションでは実行不可のため、PR #21の実測結果からの理論的な効果予測に
   留める）
6. ~~OPERATOR scope（`ResolveOperator`）のFanOut計測~~→ 2026-09-28にコード直接確認
   による分析で解消済み（新規負荷テストハーネスは作成せず）。`ResolveOperator`
   （`services/notification/fanout.go:126-138`）は`ListOperators`のページング
   呼び出しのみでper-candidateの認可チェックRPCが皆無であることをコードで確認、
   `FanOutService.FanOut`のNotifyBatch呼び出し（項目5）もscopeによらず一律に
   適用されることを確認。結果、OPERATOR scopeのFanOut経路は既に全ステップが
   recipient数に対してO(1)ラウンドトリップであり、修正対象のN+1は存在しないと
   結論。これでPhase Cフォローアップの
   全項目が完了

~~6. CreateProject p99レイテンシの根本原因分析（Phase D follow-up: pprof＋flame graph）~~
→ 解消済み。PR #14マージ後の再測定でp99スパイクの原因がproject-adminの
per-call dial（修正前）だったと確認、pprof調査は不要と判明（Phase D参照）

## 既知のギャップ

- ~~`.gitignore`のパターン漏れ~~: 解消済み。`perf/audit-writer-recordevents-loadtest`
  ブランチ（PR #15、コミット`a571c52`）で`scripts/loadtest-seed/auditwriter/{token.txt,events.json}`
  が既に`.gitignore`に追加されている。本ドキュメント作成時点の記載が古かっただけ
  （2026-09-26確認）
