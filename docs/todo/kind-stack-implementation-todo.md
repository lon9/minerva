# Kind でスタック全体を動かす 実装TODO

設計: [kind-stack-design.md](../design/kind-stack-design.md)

`deploy/helm/` の chart（コア12サービス + Hydra + データストア + Traefik + Web Console）を、ローカルの Kind クラスタ（`minerva-dev`）に Helm だけで導入し、ログインから API 呼び出しまでを通す。

- 方針: ホスト実行の goreman（`make dev*`）ではなく、全サービスを Kind 内に Helm で入れる（本番に近い形）。
- 今回の範囲: **コア + 認証の通し（Phase 0〜2）**。実行基盤（Build / Release / Flagger）・Function・Database・Metering は対象外（Phase 3 以降は別TODO）。
- ログイン: 既存の `IAM_ADMIN_LOGIN_PROVIDERS` 方式（外部 OIDC。`.env.example` は Google）に合わせる。dev 用 IdP は作らない。
- 互換性維持は不要（pre-release）。chart・スクリプトの変更は先にテスト（RED）を書く。
- Go のビルドは `flock tmp/air-build.lock` で直列化し、`./...` は使わない（AGENTS.md）。

前提となる既存の検証結果は `docs/todo/helm-core-services-implementation-todo.md`（導入順序・NetworkPolicy・Traefik の罠）を参照。

## Phase 0: 土台

- [x] 現状確認: `kind get clusters` が空であること、`docker info` が通ること、空きメモリ・ディスクを確認（目安: メモリ 9GB 以上）（2026-10-27: クラスタ無し・Docker 正常・空き約 8GB/ディスク 136GB。目安に僅かに足りないが起動できた）
- [x] `make dev-cluster-up` で `minerva-dev` を作成（専用 kubeconfig `~/.local/state/minerva/dev-cluster/kubeconfig`。他の context には触らない）
- [x] 全 Pod が Ready、`make test-dev-cluster`（`e2e/devcluster`）が通ること（`up.sh` が `storage` namespace を作っておらず workload-rbac 適用で Build 系が失敗していたため作成を追加。Knative 未導入時の `TestFunctionIsolation` は失敗でなく skip に変更。ok 222s）
- [x] 本件で使う範囲だけを決める: 外さずそのまま入れる（起動後も空き約 7GB で動作。Phase 1 でメモリが逼迫したら Flagger/zot を再検討）
- [x] 以降の手順は `export KUBECONFIG=...` で専用 kubeconfig を明示する（current-context に頼らない）

## Phase 1: 導入の再現手順（`deploy/dev/cluster/stack.sh`）

10/24〜26 は依存を手で立てていた。順序と値を1本のスクリプトにして再現可能にする。

- [x] 設計: `deploy/dev/cluster/stack.sh` と `stack-values/`（chart ごとの Kind 用 values）。冪等（`helm upgrade --install`）。`make dev-stack-up` / `make dev-stack-down` を追加（2026-10-27: `stack.sh up|down` + `stack-values/releases.tsv`（順序の正）+ `<release>.yaml`。`make dev-stack-up/down`。再実行で通ることを確認）
- [x] テスト（RED）: values と導入順序の不変条件を検査する Go テスト（例: 必須値が欠けた chart が無い、Secret 参照名が chart 間で一致する、平文の秘密が values に無い）（`stack-values/stack_values_test.go`: 全 release のレンダリング、平文の秘密、Secret 参照と作成の一致、導入順序、issuer 一致。RED→GREEN 確認済みで、release が増えるたび自動で検査対象になる）
- [x] Secret 自動生成: DB パスワード、Hydra `secrets.system`、セッション / master key 等を `kubectl create secret`（存在すれば再利用）。リポジトリには平文を置かない。生成した値は gitignore 下の state ディレクトリへ保存（`~/.local/state/minerva/dev-cluster/stack-secrets/`、mode 0600。値は argv を通さずファイル経由で適用。サービス側 Secret は各スライスで追加）
- [x] イメージ（2026-10-27: `stack.sh` の `load_images` が、values が `ghcr.io/minerva/` を参照する release のイメージだけを `flock tmp/air-build.lock` 配下で未ビルド時にビルドし `kind load`。`FORCE_BUILD=1` で再ビルド。実機で全コア Pod が起動済み）: `make images`（直列化）でビルドし `kind load docker-image --name minerva-dev`。対象はコア範囲のサービスだけ（`IMAGE_SERVICES` から絞る）。Web Console イメージ（`deploy/images/web-console`）も含める
- [x] 導入順序（todo 記載の罠を反映）:
  - [x] CloudNativePG operator → `postgres`（role と DB。IAM は `createRole`）（2026-10-27 実機: kind は instance 1 で Ready）
  - [x] `valkey`（`clientFrom` は iam-authz と iam-admin の両方）（Kind 実機で Ready）
  - [x] `clickhouse`（`clientFrom` に migrate / archive / prune の Job ラベルも含める）（Kind は 1 replica + Keeper 1 でメモリ節約。5ラベルの clientFrom 設定済み）
  - [x] `nats`（2026-10-28 訂正: 必要。サービス有効化イベント経由でしか IAM に OPT_IN サービスの有効状態が伝わらない。1 ノードで導入済み。以下は当初の誤判断: 不要のためスキップ。NATS は Project ライフサイクル発行（ADR-0090、iam-admin / project-admin の `nats.url`）と PubSub / Function 用で、url を空にすれば無効。コア範囲には入れない）
  - [x] `hydra`（`urls.issuer` は https、`tlsTermination.allowFromCIDRs` 必須、tokenHook は `/iam/token-hook`）（実機で public/admin Ready。tokenHook は `http://iam-admin.iam…/iam/token-hook`、login/consent は `localhost:8000` 前提で Phase 2 で要確認）
  - [x] `iam-nodeagent` を**最初**、次に `iam-authz`（`jwt.issuer` は https `hydra-public`、`jwksURL` はクラスタ内 http）、`iam-admin`（migrate Job）（2026-10-27 実機: 3 Pod とも再起動なしで Ready、Hydra namespace から `/iam/token-hook` に到達。**循環依存**: `hydra.clientID` は chart 必須だが、IAM Admin 自身の ServiceAccount は Operator ログイン後でないと作れない。そのため `iam-admin-hydra-client` Secret にプレースホルダーを「無い時だけ」入れて先に立て、Phase 2 のログイン後に本物へ差し替える。replicas は authz/admin とも 1）
  - [x] `notification-admin`（migrate を先）→ `notification-worker`（2026-10-27 実機: 両 Pod Ready。Hydra クライアントは iam-admin 同様プレースホルダー Secret（無い時だけ作成）で先に立て、Phase 2 で本物へ差し替える。fan-out は有効（IAM Admin は platform :8083 / public :80）。Hydra token 取得が plain http のクラスタ内経路で通るかは Phase 2 で要確認）
  - [x] `organization-admin` → `project-admin`（2026-10-27 実機: 両 Pod Ready。project が organization の platform :8094 を直接呼ぶため organization を先に。`iamPlatformAdminAddr` は `traefik-internal.traefik.svc.cluster.local:8001`（Traefik 導入までは到達不可）。project の Hydra クライアントは同様にプレースホルダー。audit / notification / NATS は off で、有効化は audit-writer 導入後・Phase 2）
  - [x] `audit-admin`（migrate を先）→ `audit-writer`（`jwt.issuer` を Hydra に合わせる）（2026-10-27 実機: 両 Pod Ready・再起動なし、ClickHouse 接続と gRPC listen を確認。insertQuorum は単一レプリカのため 1。audit-admin の audit 記録 / archive は off で、writer への送信有効化は Phase 2。audit-network-policies は未導入）
  - [x] `workload-rbac`、`storage-admin` / `storage-controller`（`seaweedfs` は dev-cluster-up が導入済み）（2026-10-27 実機: 3 release とも導入、Pod Ready。workload-rbac は storage のみ有効・SA は各 chart が作る（`serviceAccounts.create=false`）。SeaweedFS 管理鍵は `storage.sh` の `seaweedfs.env` から `storage/storage-s3-admin` Secret へ。旧 `kubectl apply` の ClusterRole/Binding/ServiceAccount が残っていると `invalid ownership metadata` になるので先に削除。`proj-<id>-storage` 内の Bucket が `Ready`(Provisioned) になり SeaweedFS に実バケットができることを確認。audit / notification 送信は off、`publicS3Endpoint` は Traefik 導入まで未到達）
  - [x] `traefik`（本番 chart。`--wait` なしで入れる: Kind は LoadBalancer が無く `--wait` が3分でタイムアウトする。旧手作りリソースが残っていると `invalid ownership metadata` で失敗するので先に削除）（2026-10-27 実機: 本番 chart で導入、Pod Ready・NetworkPolicy・`*-operator` Service 生成を確認。Kind は Service を ClusterIP にし、`internalFrom` に iam/project/organization/notification/audit/storage を明示。up.sh が手で入れた Middleware/TLSStore/IngressClass/`traefik-fn-internal`/`traefik-metrics` と `host-gateway`（goreman 向けの全リクエスト 502 になる catch-all）は `stack.sh` の pre_install_traefik で先に削除する。現状 web(8000) は SPA フォールバック先の web-console が無く 502 で、次項で解消）
  - [x] `web-console`、`mcp-adapter`（2026-10-27 実機: 両 Pod Ready・再起動なし。Console の URL はブラウザ側から見える `localhost`（Hydra :4444 / Traefik :8000）、iam-admin に `clients.webConsole` を登録。`make image-web-console` を追加（Go バイナリ無しの別ターゲット）。**chart 修正**: イメージの USER が名前 `nginx` で `runAsNonRoot` を kubelet が検証できず `CreateContainerConfigError` だったため `runAsUser: 101` を追加。**解消**: `mcp-adapter-api` の rule を Host 条件なし `PathPrefix(/)` から `Host(mcp.minerva.example)`（`storage-s3-ingress-routers.yml` と同じ固定の例示ホスト慣例）に変更し、web-console フォールバックを奪わないようにした（`TestMCPAdapterRouters_RuleIsScopedToAHost` で RED→GREEN。Kind 実機での Console 到達確認は次項の外部アクセス確定後）
- [x] `networkPolicy` の許可元（`clientFrom` / `internalFrom`）を Kind 用 values に明示（namespace + podLabels）
- [x] 外部アクセス（2026-10-27: 既存クラスタを作り直さず port-forward に決定。`make dev-stack-forward`（`stack.sh forward`）が Traefik web :8000 と Hydra public :4444 を localhost へ転送。実機で `/`・`/login`・`/iam/login` が 200、Hydra discovery 200、トークン無し / 不正トークンの API が 401。**罠**: Traefik release が mcp-adapter の Host 修正前の ConfigMap のまま残っており `/` が MCP の `no bearer token` 401 を返していたため、`helm upgrade` で解消。stack.sh の再実行で必ず最新化される）
- [x] 手置きの残骸（`iam` namespace の `postgres-0` など）が残っていれば削除（2026-10-27: 全 namespace の Pod を確認し、残骸なし）
- [x] `make dev-stack-down`: stack の release と Secret を削除（クラスタ自体は `dev-cluster-down`）（2026-10-27 実機: down → up をゼロから再実行して全 Pod Ready（up 約 3 分）。保持 namespace に作った `storage/storage-s3-admin` が残っていたため down で削除、状態ディレクトリ不在でも失敗しないよう `rm -rf` に変更。cert-manager 等 up.sh 由来と CNPG の CRD（Helm 仕様）は意図的に残る）

## Phase 2: ログイン〜API の通し

- [x] ログイン用 OAuth クライアントを用意（既存方式のまま。`IAM_ADMIN_LOGIN_PROVIDERS` / `client_secret_ref`）。**ユーザー作業**: プロバイダ側に Kind 用の redirect URL（`IAM_ADMIN_LOGIN_REDIRECT_URL`、Web Console の `IAM_ADMIN_WEB_CONSOLE_REDIRECT_URLS`）を登録する
- [x] iam-admin chart の値（2026-10-27: `stack.sh` が `~/.local/state/minerva/dev-cluster/login.env`（mode 0600、手書き。キー: `LOGIN_GOOGLE_CLIENT_ID` / `LOGIN_GOOGLE_CLIENT_SECRET` / `BOOTSTRAP_OPERATOR_EMAIL`）があれば `iam-login-google` Secret と iam-admin の overlay values を生成して `helm upgrade` に渡す。無ければ従来どおりログイン無しで入る。overlay のレンダリングは helm template で確認済み、実機ログインはユーザーの OAuth クライアント待ち）: `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`（必要なら `..._PROVIDER`）、ログインプロバイダ、client secret の Secret 参照、Web Console の client / redirect URL
  - 2026-10-31: `login.env` に `LOGIN_GITHUB_CLIENT_ID` / `LOGIN_GITHUB_CLIENT_SECRET` を書けば GitHub プロバイダ（ADR-0120 `type: github`）も seed する。Google と GitHub はどちらか片方でも併用でも可（secret はそれぞれ `iam-login-google` / `iam-login-github`）。`login.env` が無ければリポジトリの `.env`（`IAM_ADMIN_LOGIN_PROVIDERS` の client_id、`LOGIN_*_CLIENT_SECRET`、`IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`）を fallback に使う（`dotenv_login_vars`、`.env` は source せず必要キーだけ読む）。overlay のレンダリングのみ確認、実機ログインは各プロバイダへ `http://localhost:8000/iam/login/callback` を登録してから
- [x] Web Console からログインできる（2026-10-27 実機: Google ログイン → Console。道中で3件の穴を修正: Traefik chart に `/iam/login|consent|logout` の公開ルートが無く SPA と無限リダイレクト（a49a97fb）、Hydra `urls.self.public` 未設定でログイン後に issuer（クラスタ内 https）へ飛ばされた（538f0212）、SPA が「ブラウザから見える Hydra URL = トークンの iss」と仮定していた（72585c84、`hydraIssuer` を追加））
- [x] bootstrap email のユーザーが Operator として CLI でログインでき、IAM 権限カタログを seed できる（2026-10-27 実機。CLI の Device flow を Kind で通すため: iam-admin に `hydra.browserURL`（`IAM_ADMIN_HYDRA_BROWSER_URL`、e382a779）、Traefik に `/iam/device*` ルート、`clients.cli`、`stack.sh forward` に Operator 入口 :8001 を追加。CLI プロファイルは `kind`（古い goreman 用 `default` は触らない）。**残**: ログイン時の内部 Project admin 付与は seed 前に失敗済みなので、Operator の再ログイン後に成功するか未確認）
- [x] Hydra クライアントのプレースホルダー差し替えと SA の trust 登録・カタログ取り込み（2026-10-27 実機: `make dev-stack-bootstrap`（`deploy/dev/cluster/bootstrap.sh`）。iam-admin / project-service / notification-service の SA を作成し Secret と overlay（`stack-secrets/overlays/<release>/`、stack.sh が最後に重ねる）へ反映、`stack.sh up` で再導入、project / notification / iam のカタログを IAM へ。冪等。**罠**: notification-worker の `iamPlatformAdminAddr` / `iamAdminAddr` が iam-admin の Pod 直指定だと `missing X-Minerva-Principal-Id header`（ForwardAuth を通らない）。Traefik 経由に修正済み）
- [x] トークン取得 → Traefik 経由の ForwardAuth（2026-10-27 実機: CLI の Device flow で取得したトークンで web :8000 / internal :8001 の RPC が通り、トークン無し・無効トークンはどちらも 401）
- [x] Organization → Project 作成 → 通知用 RoleBinding の自動付与（2026-10-27 実機: テナント CLI（プロファイル `kind`）で `organizations create` → `project create`。IAM の `role_bindings` に `iam.security.reviewer`（notification グループ）と作成者の `strategos` が付いた）
- [x] 監査ログ: audit-writer / audit-admin へイベントが入り、Operator から照会できること（2026-10-27 実機: iam-admin / project-admin の `audit.writerAddr` を有効化。Organization と Project の作成で `iam.role_binding.create` ×2 と `project.project.create` が ClickHouse に入り、`minerva audit list --project` で取得できた。**穴**: kind の bootstrap に audit の信頼済み SA 登録とカタログ取り込みが無く、照会は `permission denied` だった（`bootstrap.sh` に追加）。2026-10-27 追記: organization-admin と storage-admin の送信を有効化（`bootstrap.sh` に両サービスの信頼済み SA 登録・Hydra Secret・storage カタログ取り込みを追加）。実機で Organization 作成の `organization.organization.create`（source_service=organization）が ClickHouse に入ることを確認。storage-admin は起動時に audit 記録 on を確認したのみで、イベント発生までは未確認。Operator CLI に audit 照会コマンドは無く（Operator Console のみ）、プラットフォーム照会は未確認）
- [x] storage-controller の実バケット作成（Phase 1 で `Bucket` が `Ready`・SeaweedFS に実バケットができることを確認済み。2026-10-28: Project 経由の通しも確認。`project services enable storage` → `buckets create` → Bucket CR `Ready`、`storage.bucket.create` の audit イベントが source_service=storage で ClickHouse に入った。**穴**: Kind スタックに NATS が無く、サービス有効化イベント（ADR-0100）が IAM に届かず、有効化しても authz が常に「service not enabled」だった。NATS を単一ノードで追加し iam-admin / project-admin の `nats.url` を設定。nats chart は replicas=1 でも `cluster {}` ブロックを出して JetStream メタリーダーが選ばれなかったため、1 レプリカ時は省くよう修正）
- [x] registry-admin と zot のトークン連携: **範囲外としてスキップ**（zot / registry-admin は今回のスタックに含めていない）
- [x] iam-nodeagent の socket 経由の authz 呼び出し（サービス側が UDS を使っていること）（2026-10-27 実機。実際は一度も UDS を使えておらず、常に直接フォールバックだった。**chart の穴3件**: (1) nodeagent が `IAM_NODEAGENT_SOCKET_PATH` を設定せず `/tmp` にソケットを作っていた、(2) hostPath が root 所有で非 root の nodeagent が bind できなかった（root・primary group=`socketGID`・capability 全 drop に変更）、(3) クライアント 18 chart が `supplementalGroups` に socket の GID を持たず 0660 のソケットに繋がらなかった（`authz.socketGID` を追加、`deploy/helm/authzsocket` の横断テストで担保）。確認: project-admin のフォールバック先を無効にしても認可つき `project get` が成功）
- [x] 通しを自動化できる箇所は `e2e/devcluster` にテスト追加（外部 IdP を要するログイン自体は手動確認のまま）（2026-10-27: `e2e/devcluster` は CRD・コントローラ層の実 apiserver テストで、スタックの通しにはログイン済みトークンが要るため追加せず。代わりに今回の穴は chart 単体テスト（nodeagent の socket path / securityContext、`authzsocket` 横断、`stack-values`）で再発防止した）

## Phase 3 以降（別TODO・今回は着手しない）

- 実行基盤（Application の Build → Release → Flagger）は [kind-stack-exec-platform-implementation-todo.md](./kind-stack-exec-platform-implementation-todo.md) に切り出した
- Function（Knative）、Database（CNPG）、Metering、PubSub
- 本番相当の Helm 配線の穴: Postgres のバックアップ（`deploy/helm/postgres` に ObjectStore / ScheduledBackup が無い）、NATS の認証・TLS、SeaweedFS の冗長構成

## 完了後

- [x] `docs/todo/helm-core-services-implementation-todo.md` の「未検証」項目を更新（2026-10-27）
- [x] `docs/guides/RUNBOOK.md` に Kind スタックの起動・停止・トラブル対処を追記（2026-10-27）
- [x] `deploy/README.md` の `dev/` 行に stack スクリプトを追記（2026-10-27）
