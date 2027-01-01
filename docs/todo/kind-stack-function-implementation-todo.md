# Kind スタックに Function（Knative） を載せる 実装TODO

Knative Serving を Kind に導入し、`function` chart（`function-admin` + トリガーディスパッチャ）で Function の作成 → ビルド → 呼び出しを通す。private リポジトリ（GitHub App、ADR-0121）からのデプロイも含む。

- 設計の正: [function-design.md](../design/function-design.md) / [function-implementation-todo.md](./function-implementation-todo.md) / [function-spike-plan.md](../spikes/function-spike-plan.md)。ADR-0108（Knative）・0112（カスタムドメイン）・0114（inline ソース）・0121（private リポジトリ）。
- 現状: `deploy/cluster/knative/apply.sh`（serving-core のみ、networking 層なし）はあるが、`up.sh` / `stack.sh` からは呼ばれていない。`function` chart は Kind 未導入。GitHub App は連携済み（ユーザー確認済み）なので private リポジトリの実機確認が可能。
- **最大のリスクはメモリ**: Knative の導入前に `kubectl top` で現在の消費量を測り、Phase 0 で可否を判断する。
- 範囲外: Go の inline ソース（`go.sum` が大きく不可）、tarball ソース（Build Pod 未対応）。

- 方針: 実行基盤・Database と同じ。ホスト実行の goreman（`make dev-*`）ではなく `deploy/dev/cluster/stack.sh` / `bootstrap.sh` / `stack-values/` を拡張し、`deploy/helm/` の chart を Kind（`minerva-dev`）に Helm だけで導入する。互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。
- 各 Phase の共通手順: ①`stack-values/` の values と不変条件テストを RED で書く → ②`releases.tsv` に追記（順序の正。`TestInstallOrder` 等が自動で検査する）→ ③`stack.sh up` で実機導入 → ④実機で見つかった chart の穴を RED→GREEN で直す → ⑤RUNBOOK / `deploy/README.md` を更新。
- 着手前に `kind get clusters` と `free -g` を確認し、空きメモリを各 Phase の完了時に記録する（Phase 0 の実績は空き約 7〜8GB）。メモリが逼迫したら Flagger / zot / Prometheus の保持など既存側を縮める前に、まずユーザーに確認する。

## Phase 0: 土台・メモリ判断

- [x] 現状確認: 導入前の空き（available）約 7GB、導入後（Knative core 4 Pod + function 2 Pod + 再デプロイ後）も約 8GB で逼迫なし。metrics-server は無く `kubectl top` は使えないため `free -g` で判断した（2026-10-30）
- [x] `apply.sh` は `stack.sh` の `pre_install_orchestrator` から呼ぶ（orchestrator が Knative の Configuration / Revision を watch するため、その前に CRD が要る）。`up.sh` は触らない。`apply.sh` は元から冪等で、`stack.sh up` を3回流して確認済み
- [x] `stack-values/function_test.go` を RED で追加（RED→GREEN 確認済み。orchestrator の `knativeEnabled` / invoker イメージのテストも後から追加）: 導入順、`kubeClusters` と Knative CRD の前提、Traefik ルートのポート、Hydra Secret 名の一致、平文の秘密が無い

## Phase 1: 導入

- [x] Knative serving-core を Kind に導入（`config-features` / `config-autoscaler` / `config-observability` 適用）。Pod Ready と CRD 確認
- [x] `function` chart を `releases.tsv` へ（release 名 = chart 名 = `function`）。`function-admin` とトリガーディスパッチャの両方が起動する
- [x] `workload-rbac` の Function 用コンポーネント有効化、orchestrator / build 系の設定（Function 用 Build、レジストリ push 先）を確認。registryHost は build-admin と一致をテストで固定。Function 用 Build 自体の通しは Phase 2
- [x] `bootstrap.sh` に Hydra クライアント登録と信頼済み SA 登録（function-admin と dispatcher の2つ。dispatcher は `service_group=function`）

### Phase 1 で実機から見つかった穴（RED→GREEN で修正済み）

- `workload-rbac` の function 用 ServiceAccount / ClusterRoleBinding が `paas-system` 固定だった。`functionNamespace` を追加（dispatcher が Function を list できず forbidden）。
- Traefik chart に FunctionService / ServiceOperator（`function-operator` Host）/ FunctionPlatform(Admin)Service の経路が無かった（ローカル dev 設定にだけあった）。`operatorServices` に `function` を追加。
- Kind の orchestrator に `knativeEnabled` と `functionInvokerImage` が無く、`function-unavailable` コントローラだけが動いていた。
- Kind の iam-admin に `functionPlatformAddr` が無かった（Workload Identity 束縛時の所有確認）。
- `bootstrap_sa` は client id を values の最上位 `hydra:` に書くため、1 release に 2 Deployment を持つ function chart 用に `admin.` / `dispatcher.` の overlay 出力を追加。`load_images` は chart 名ではなく values の `repository:` からイメージ名を引くように一般化。

## Phase 2: 通しの実機確認

- [x] Project で `function` を有効化 → inline ソース（Node）で Function 作成 → Build → Knative Service Ready → HTTP 呼び出し（2026-10-30。`--source-dir` の Node 関数が `hello from kind` を 200 で返した。呼び出しは `traefik-fn-internal` に `Host: <function-id>.<ns>.svc` を付けて確認。ホストからの公開経路 `https://<slug>.apps.localtest.me` は 443 のフォワードが無く未確認）
- [x] スケール・ゼロ → 再呼び出し（cold start）。runtime class（gVisor）で動くこと（0 Pod まで縮み、再呼び出しは cold start 約 1.4 秒で 200。Pod は `runtimeClassName=gvisor`、env namespace では gVisor 無しの Pod が VAP で拒否されることも確認）
- [x] トリガー（PubSub）: Topic `orders` → Subscription `thumbs` → `--trigger 'orders|orders|thumbs|1|/events'` で、`pubsub messages publish` した `{"order":43}` が Function に `POST /events` で届いた（2026-10-30。Pod 起動済みなら約2秒）。`status.triggers` が空のままで CLI の TRIGGERS が `orders:Pending` のまま残った件は、**原因は古いイメージ**（解決済み、2026-10-30）: Kind に載っていた `function-trigger-dispatcher:0.1.0` が 10/14 ビルドで、`StatusWriter`（10/17）より前だった。`stack.sh` は同じタグのイメージが Docker に有れば再ビルドしないため、`make image-function-trigger-dispatcher` → `kind load docker-image` → `kubectl rollout restart` で差し替えたところ、`samples` Project で Trigger を足した直後に `Running` / TRIGGERS `ok` になった（コード修正なし）。他のイメージも古い可能性があり、疑わしいときは `FORCE_BUILD=1 stack.sh up`。スケジュール（CronJob）トリガーは確認済み（2026-10-30）: `privhello` に `--schedule 'tick|* * * * *|GET|/'` を `functions update` で付けると CronJob `fn-<id>-s<hash>` が作られ、次の分に Job が Complete、invoker のログは `function-invoker: call succeeded`（`GET /`）。`--schedule` を空にするフラグは無く（付けると必ずパースされる）、止めるには cron を稀なもの（`0 0 1 1 *`）に置き換えた
- [x] Workload Identity で Function から Storage / Database 等を呼べる（2026-10-30）。`samples` Project の Function `privdb`（`minerva-samples` の `functions/database`、private リポジトリから Build）に、Application 用に作った ServiceAccount を `workload-identity-bindings create --function` で束縛。内部経路で `POST` → 201、`GET` で新規行と Application が10/29に書いた行の両方が返り、Pod が projected token を交換して `GetConnectionInfo` / `ReadDatabaseCredentials` → `verify-full` で接続できた。Storage は未確認（同じ交換経路のため追加確認は見送り）
- [x] 他 Project の Function に到達できない（`e2e/devcluster` の `TestFunctionIsolation_RealClusterEnforcesKnativePolicies` が skip でなく 12 プローブ全て PASS、2026-10-30）
- [x] Project 削除で Knative Service / Build 成果物が後始末される（2026-10-30）。**1 回目は失敗**: `fncheck`（registry/build/pubsub/function を有効化、application は未有効）を削除し、`projects.delete_requested_at` を 31 日前にしてカスケードを起動すると、Project は `DELETED` になったが Environment CRD・Namespace・Function・Build 4 件・Revision が全て残った。原因は、Environment の回収が Application の `OnProjectDeleted` だけで、Application は `OPT_IN` のため有効化しない Project ではスナップショットに入らないこと（Function・Database・Build・Release は `pkg/envensure` で自分の Environment を作るのに、Application を有効にしなくても使える）。**修正**: 依存の種類 `CLEANUP` を追加（`ServiceDependency.Kind`・`ProjectDeletionEdgeKind`・`svcgraph.Cleanup`）。依存元が有効なら、依存先が未有効でも `OnProjectDeleted` をカスケードに入れる。function / database / build / release が `application` を `CLEANUP` で宣言（ADR-0075 Decision 5・ADR-0076 に追記）。**再検証**: 新しい Project（function だけ有効）に Function を作って削除 → application タスクが DONE、Namespace・Environment・Function が消え `DELETED`（約 1 分）。zot 側（2026-10-30 確認）: SeaweedFS の `sys-registry-blobs/zot/zot/<project-id>/` を filer の HTTP 一覧で直接見ると、削除済み `fncheck` のリポジトリ `fn-*` は `index.json` のマニフェストに `ref.name`（タグ）が無く、タグは全て削除済み。マニフェストとブロブ（計約 100MB）は残っているが、`ProjectPurger` の設計どおり zot の GC（`gcDelay` 1h・`gcInterval` 24h）が回収する対象（GC 実行後の消滅までは未確認）。レジストリ API はカタログに Bearer 認証が要るため、確認には S3 側を見るのが早い

### Phase 2 で実機から見つかった穴（RED→GREEN で修正済み）

- `bootstrap.sh` の catalog 取り込みループに `function` が無く、`project services available` に出ず `EnableService` が Internal だった。
- Traefik の `networkPolicy.internalFrom` に `function` namespace が無く、function-admin から IAM / Project（8001）へ i/o timeout。
- `workload-rbac` の function-admin に `environments` の create（`pkg/envensure`）と `applications` の list（`pkg/hostalloc`）が無く、CreateFunction が Internal。
- build-controller に `functionBuildpacks`（Google Cloud Buildpacks `google-24`、uid/gid 33）が無く、Function のソース Build が `SourceUnsupported`。`load_build_images` でノードへ pre-pull する。
- **罠**: `stack.sh up` は毎回 `svc/zot` を作り直す（`pre_install_zot`）ので ClusterIP が変わり、`make dev-stack-bootstrap` を再実行するまで kubelet の pull が 401（`credentials refused`、client_id 空）になる。その間に出来た Knative Revision は `ProgressDeadlineExceeded` で戻らないため、再デプロイが要る。
- `nats-tenant` の `networkPolicy.clientFrom` が空で、dispatcher が NATS（4222）へ i/o timeout。`function` namespace の `app=function-trigger-dispatcher` を許可。
- **罠**: Knative のユーザーコンテナ名は `app`（`user-container` ではない）。ログは `kubectl logs <pod> -c app`。
- **罠**: `pubsub messages publish` は Topic **ID** を取る。名前を渡すと InvalidArgument でなく Internal（uuid 構文エラー）になる。
- **罠**: `stack.sh up` / `bootstrap` のたびに 8000/8001/4444 のフォワードが落ちる（kind-stack-preflight）。
- **罠**: `project services enable` の直後は IAM authz のキャッシュで `service "function" is not enabled` の FailedPrecondition が数十秒続く。リトライで通る。
- `function` は `pubsub` を前提とするサービス（`project services available` の REQUIRES）。依存を満たさない状態での挙動は未確認（今回の Internal は上記のネットワーク・RBAC の穴が原因）。

## Phase 3: private リポジトリからのデプロイ（ADR-0121）

- [x] 前提: GitHub App は連携済み。秘密鍵は `$STATE_DIR/github-app.env`（mode 0600、手置き）から `stack.sh` の `write_github_app_overlay` が Secret `application/application-admin-github-app` にだけ入れる。values に平文は出ない（`stack-values` の平文検査も通る）。GitHubInstallation `ghi-173409687`（アカウント `lon9`、`samples` Project に紐づく）は Active
- [x] private リポジトリ `lon9/minerva-samples` を Git source にした Application を作成 → Build が installation token で clone できる → Release まで通る（2026-10-29 に `applications/database` で実施済み、2026-10-30 に再確認: Build `bld-0wypb0dai8` は `credentialref: gcr-0q0mte4c3e`、`resolvedcommit` 付きで SUCCEEDED、`dbsample` が READY_REPLICAS 1）。github-app 無効の時期の Build は `GitHubInstallationUnavailable` で失敗しており、メッセージは「GitHub App credentials are not enabled on this platform」
- [x] 同じ経路で Function も private リポジトリからデプロイできる（2026-10-30）。`functions/hello`（Go、`--runtime go --entry-point Hello --git-credential gcr-0q0mte4c3e --git-context-dir functions/hello`）で Build SUCCEEDED（`resolvedcommit` 38423ed）→ Version READY → `VersionServing` → 内部経路で `Hello, private!` を 200。**実機で見つかった穴（RED→GREEN）**: `workload-rbac` の function-admin に `gitcredentials` の get が無く `DeployFunction` が Internal（`TestFunctionAdminCanReadTheGitCredentialsABuildNames`）
- [x] 権限の無いリポジトリで明確なエラーになり、他 Project の installation を使えない（2026-10-30）。別 Project から `samples` の installation で `git-credentials create --type github-app` すると NotFound、`github-app repositories list` も NotFound（存在を漏らさない）、`installations list` は空。連携の無い Project で任意の installation ID も NotFound。installation が届かないリポジトリ ID は InvalidArgument「repository … is not reachable by installation …」。**未確認**: App 側で特定リポジトリだけを許可した（`repositorySelection: selected`）installation での拒否（今回の installation は `all`）。GitHub 側で App のインストール先を絞る必要がある
- [x] `docs/adr/0121` の status は当時 proposed で、accepted 化はユーザー判断として保留した（2026-10-31 に accepted 化済み）。確認結果は上記に記録

## 完了後

- [x] `e2e/devcluster/function_test.go` を追加（`TestFunctionOnKindStack_DeployedInlineSourceAnswersThroughTheInternalGateway`、約1分）。新規 Project で registry / build / function を有効化 → Environment → Function → inline Node ソースを `DeployFunction` → Version Ready → `traefik-fn-internal` への port-forward 越しに `Host: <function-id>.env-<id>.svc` で 200 を確認。初回は `registry` 未有効で Build が `PushNotGranted` になり落ちた（function の REQUIRES は pubsub だけで build / registry は任意）。private リポジトリ経由は GitHub App の資格情報が手元の `github-app.env` 前提のため e2e にはせず、上の手動確認で記録。ポートフォワードは `pubsub_test.go` の `portForwardService` に一般化
- [x] `RUNBOOK.md` に "Function (Knative) on the kind stack" を追加、`helm-core-services-implementation-todo.md` の Knative の行に Kind での適用方法を追記。`deploy/README.md` は `cluster/` の行に `knative` が既にあり変更不要
