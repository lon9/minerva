# AI Service 実装TODO

設計は [ai-service-design.md](../design/ai-service-design.md)、決定は [ADR-0128](../adr/0128-ai-credentials-byok-in-dedicated-ai-service.md)（`ai`サービスとBYOK）。accepted。実装の中で確認した結果は各項目に反映する。

進め方: 各Phaseは先にテストを書く（RED）。`ai-admin`の各RPCと、Authzの評価の変更は、**認可拒否のテストを最初に**書く。互換性維持は不要（pre-release）。Go のビルド・テストは対象パッケージに絞る（全体の`./...`は走らせない）。DBを使うテストはDockerが要る（AGENTS.mdの注意を参照）。

## Phase 0: 確認（コードのスパイク）

結果は各項目の下に追記し、設計書の未決事項を更新する。

- [x] S1: `mcp-adapter`が公開する読み取りツールで、原因分析に必要な情報が取れるか（2026-10-31、コード調査）
  - 取れる: `GetBuild`（`phase`、`conditions[]`の`reason`／`message`、`resolved_commit`）、`GetBuildLogs`（終了後のアーカイブ。コンテナごと4MiBで切り詰め）、`GetRelease`／`ListReleases`（`phase`、`conditions[]`、`traffic_percentage`）、`GetApplication`（`conditions[]`）、`GetWorkloadMetrics`
  - **足りない1: 実行中のワークロードログ**（2026-10-31解消）。`GetWorkloadLogs`はserver-streamで`paas.mcp.v1.tool`が付いておらず、MCPツールに出ていない（`services/mcp-adapter`にstreaming対応も無い）。「起動時のクラッシュ」の分析に必須。→ **決定: 非streamingの`QueryWorkloadLogs`を`WorkloadObservabilityService`に足してMCPツール化**（`workload_observability_query_workload_logs`、読み取り専用。`ai`がgRPCで直接呼ぶ案は採らない）。`limit`は既定100・上限1000、直近のN行を時刻昇順で返す。ストリーム版と認可・検証・範囲解決を共有（`planLogs`）。テスト: `services/workloadobs`（`-race`、91.9%）、`services/mcp-adapter`。SDK（`sdk/go/workloadobs`の`QueryWorkloadLogs`。`Follow`は拒否）とCLI（`minerva workloads logs`の`--follow`なしは単発の`QueryWorkloadLogs`、`--follow`ありは従来のstream）にも対応済み。テストは`sdk/go/workloadobs`（93.3%）と`cli/pkg/workloadobs`（89.5%）で`-race`がGREEN
  - **足りない2: Kubernetesイベント**（ImagePullBackOff、OOMKilled、Unschedulableの理由）（2026-10-31解消）。専用のRPCは作らず、Orchestratorが診断した理由をReleaseの`Ready`条件の`reason`に載せる既存の方式（`application_diagnosis.go`）を使う。調査の結果、`ImagePullFailed`／`NonRootRequired`／`QuotaExceeded`／`ReadinessProbeFailed`は既にあり、足りなかった`OutOfMemory`（`OOMKilled`、`CrashLoopBackOff`より優先）／`CrashLoop`（終了コード付き）／`Unschedulable`を追加した。`Unschedulable`のメッセージはスケジューラの原文（ノード名・台数）をテナントに見せないため固定文。該当Podで`ApplicationReconciler`を起こす。テスト: 単体（優先順位、別Releaseの無視、Pending中のimage pullをUnschedulableにしないこと）とReconciler経由、`services/orchestrator`全体GREEN（`-race`、83.0%）
    - 範囲外: 診断は`RollingOut`／`ProgressDeadlineExceeded`のRelease（ロールアウト中）だけが対象。Active後にOOMで落ち続けるケースは載らない。それは`GetWorkloadMetrics`（メモリ・READY_REPLICAS）と`QueryWorkloadLogs`で分析する。実クラスタでの確認は未実施
  - `GetBuildLogs`は実行中は`FAILED_PRECONDITION`。ビルド失敗の分析は、終了後のアーカイブ待ちを考慮する
- [x] S2: 利用者トークンの転送（on-behalf-of）（2026-10-31、コード調査。実機未確認）
  - `mcp-adapter`は受け取ったBearerをそのまま`paas.WithTokenSource`に渡して呼ぶ（`cmd/mcp-adapter/main.go`）。`ai`も同じ形でユーザーのトークンを転送すれば呼べる。検証は`pkg/tokenverify`でaudience固定（`minerva-gateway`）なので、`ai`が受けるトークンのaudienceも同じにすれば転送でそのまま通る
  - アクセストークンの寿命は10分（`deploy/helm/hydra/values.yaml`）。分析は1回の実行が10分未満なので足りる。承認機構は作らない(Phase 7、設計書§10)ので、元のトークンを持ち越す場面は無い
  - 注意: `ai`自身の身元（信頼済みSA）と、転送する利用者のトークンは別。`on_behalf_of`は利用者のトークンの`sub`から取る
- [x] S3: `pkg/secretbox`にAADを足す影響範囲（2026-10-31）
  - 現状のAADは鍵ID固定（`secretbox.go`の`Seal`／`Open`）。呼び出し元は`services/iam/admin`の4ファイルのみ（`identity_provider.go`のSeal、`identity_provider_rotate.go`のOpen→Seal、`hydralogin/provider_registry.go`のOpen、`hydralogin/login_state.go`のSeal／Open）
  - 方針: `Seal(plaintext, aad)`／`Open(s, aad)`にし、内部のAADは`keyID || 0x00 || aad`とする（鍵ID差し替え検知を維持）。`LoadKeyring`と`NewKeyring`は変更不要。`rotate-secret-key`は`resealSecret`が旧AADで開いて同じAADで封じ直すだけだが、行ごとのAADが要るので、rewrapのコールバックに行IDを渡す。`login_state.go`はプロバイダ行ではないので固定のAAD（例: `idp-login-state`）を使う
  - 互換性は不要なので、旧AAD（鍵IDのみ）の暗号文の読み取りは残さない
- [-] S4: Authzの差し込み点（2026-10-31に調査したが、ADR-0129を取り下げたため不要）
- [x] S5: `CheckMembership`の呼び出し元（2026-10-31）
  - 呼び出し元は2つ: `services/project`（`OrganizationMembershipClient`、`CreateProject`のガード）と`services/iam/admin`（`OrganizationMemberDirectory`、`connect_user.go`）。どちらも`(bool, error)`を返す薄いラッパー。ほかに`sdk/go/organizationplatform`、`cli-operator/internal/organizations`、`scripts/loadtest-seed/createproject`、`cmd/mcp-adapter`のルーティングテスト
  - `role`追加で変わるのは、proto（`CheckMembershipResponse`）、`services/organization/platform_server.go`、2つのラッパーとそのインターフェース、`sdk/go/organizationplatform`、`cli-operator`の表示、各テストのfake。既存の呼び出し元は`is_member`だけ見ればよいので挙動は変わらない。`ai`は新しい呼び出し元として`role==owner`を使う
- [~] S6（Gemini＋Alibaba `qwen-flash`で実施。Phase 1の結合確認を参照。Anthropic本家は実キー待ち）: `openai_compatible`と`anthropic`のツール使用の差（2〜3モデルで実機確認）。Capabilityマトリクスの初期値

## Phase 1: 共通の前提（他サービスの変更）

- [x] `pkg/secretbox`: `Seal`／`Open`にAADを渡せるようにする。IdP（`services/iam/admin`、`hydralogin`）の呼び出しを`idp／provider_id`のAADに直す。**暗号文を別のAADで開くと失敗するテストを最初に書く**（2026-10-31完了）
  - `Seal(plaintext, aad)`／`Open(s, aad)`。内部のAADは`keyID || 0x00 || aad`。IdPは`repo.IdentityProviderSecretAAD(id)`（`idp/<id>`）、ログイン状態Cookieは固定の`idp-login-state`。旧AADの読み取りは残していない
  - テスト: `pkg/secretbox`（AAD不一致・省略で`ErrDecrypt`）、`hydralogin`（別providerへ貼った暗号文を拒否）、`cmd/iam-admin`のローテーション（Docker実行でGREEN）
- [x] rewrapの共通化: `ReencryptIdentityProviderSecrets`のcompare-and-swapの処理を、テーブルに依存しない形に切り出す（IdP側はそれを使う）。既存のテストが通ること（2026-10-31完了）
  - `secretbox.Rewrap(ctx, keys, []RewrapItem{ID, AAD, Sealed}, swap)`。行の一覧とCASの書き込みは呼び出し側が渡す。開けない行はエラーに集めて続行、swapのエラーは中断。IdP側は`ReencryptResult = secretbox.RewrapResult`で薄いアダプタ
- [x] Organization: `CheckMembershipResponse`に`role`（`owner`／`member`）を足す。`buf generate`。Project Service・IAM Adminの呼び出し元と`sdk/go/organizationplatform`を直す。`owner`と`member`を区別して返すテストを先に書く（2026-10-31完了）
  - `PlatformServer.CheckMembership`は`GetMember`で引き、`ErrNotFound`は`is_member=false`・`role`空。SDKは`(isMember, role, err)`、`cli-operator organizations check-membership`は`true <role>`／`false`を表示。Project Service・IAM Adminのラッパーは`is_member`しか見ないので変更なし
- [-] SAの`kind=agent`、Authzのtier上限、監査の`actor_kind`（ADR-0129）: 作らない(2026-10-31決定)。実装済みだったが全て削除した（`agent_service_accounts`、`ServiceAccountKind`、`applyAgentTierCap`、`is_agent`、`actor_kind`、CLI／SDK／Console）。通常のSAに、writerまでの権限のカスタムロールを束縛する運用にする。AIの読み取り専用は許可リストで保証する（設計書§10）。ADR-0129は取り下げて削除した

## Phase 2: `ai`サービスの骨格と資格情報

- [x] `proto/paas/ai/v1/ai.proto`・`ai_operator.proto`、`buf generate`、`buf lint`（2026-10-31完了）
  - `AiService`は資格情報のCRUD＋`SetAiCredentialEnabled`＋`VerifyAiCredential`＋`GetEffectiveAiCredential`。`AiOperatorService`はOPERATOR（1行）用で、メッセージはai.protoと共有。応答は`api_key_set`のみでキーの一部も返さない。資格情報RPCにはmcp annotationを付けない（ツール公開しない）
  - `AnalyzeFailure`（Phase 5）、`GetAiUsage`（Phase 4で記録が入ってから）、`StartRun`系（Phase 7）は、実装と一緒に足す
- [x] `db/ai`スキーマとマイグレーション（`ai_credentials`、`ai_usage_daily`、`ai_runs`）、`db/airepo`。testcontainersで、1スコープ1行の制約、CHECK制約（operatorは`scope_id`がNULL、`openai_compatible`は`base_url`必須）、暗号文のAAD不一致での復号失敗のテスト（2026-10-31完了）
  - `db/ai`（`Migrate`、`dbtest`、`000001_create_ai`）と`db/airepo`（`CredentialRepository`）。`ai_usage_daily`と`ai_runs`はテーブルのみ（リポジトリはPhase 4）。`ai_usage_daily`は資格情報の削除でカスケード削除、`ai_runs.credential_id`は`SET NULL`で実行記録を残す
  - `openai_compatible`は`base_url`必須（CHECK）。`anthropic`は任意（空ならapi.anthropic.com。2026-11-06にAnthropic互換の他社エンドポイントを許可するため緩和）。AADは`CredentialSecretAAD(scope, scopeID, id)` = `scope/scope_id/id/ai-credential`。IDはAADに入るので呼び出し側が先に採番して封じてから`Create`する
  - `Create`は`ErrScopeTaken`（1スコープ1行）／`ErrInvalid`（CHECK違反）に写像。`RewrapSecret`は鍵ID＋nonceのcompare-and-swap、`List`は`rotate-secret-key`用
  - テスト（Docker実行でGREEN）: `db/airepo`（AAD不一致・別scope_idで`ErrDecrypt`、1スコープ1行、CHECK違反6種が行を残さない、更新でキー保持／置換、検証結果の記録、削除のカスケード、CAS rewrap）
- [x] `services/ai/permissions.go`（`ai.credentials.read`／`write`／`delete`＝admin、`ai.use`＝writer、`ai.usage.read`＝reader）と`ServiceOperatorService.DescribeCatalog`（ライフサイクル`OPT_IN`、依存`iam` HARD）（2026-10-31完了）
  - `services/ai/permissions.go`（`PermissionSpecs`／`AllPermissionKeys`）と`service_operator_server.go`。`OnProjectDeleted`でPROJECTの資格情報（暗号化キー）を消すので`HandlesProjectDeletion=true`。`ProjectPurger`インターフェースだけ定義済みで、`airepo`を使う実装（`GetByScope`＋`Delete`、`ErrNotFound`は成功扱い）は資格情報のサービス層と一緒に足す
  - テスト: tier割り当て、DescribeCatalog（lifecycle・依存・テナント拒否）、OnProjectDeleted（非trusted拒否・空ID・DONE／FAILED）。`cmd/iam-admin`の`seed-iam-permissions`への`ai.AllPermissionKeys`同梱は`cmd/ai-admin`の項目で行う
- [x] 資格情報のサービス層: 作成・更新（空の`api_key`は保持）・削除・有効化・無効化・取得・一覧。**認可の拒否テストを最初に**: PROJECTは`ai.credentials.*`、ORGANIZATIONは`owner`のみ（`member`・他組織のownerを拒否）、OPERATORは`is_operator`のみ。応答とログにキーが出ないテスト（2026-10-31完了）
  - `services/ai`: `CredentialCore`（検証・封印・proto変換。認可はしない）を`ConnectServer`（テナントの`AiService`）と`OperatorConnectServer`（`AiOperatorService`）が共有。PROJECTは`permcheck.Require`（Create／Update／SetEnabledが`write`、Deleteが`delete`、Get／Listが`read`）、ORGANIZATIONは`OrganizationRoles.OrganizationRole`が`owner`を返すときだけ許可（ロール取得の失敗はfail-closedで拒否、プロジェクト権限は見ない）、OPERATORは`is_operator`のみ
  - IDで引くRPCは、行を読んでからその行のscopeで認可する。テナント側から見てOPERATORの行は`NotFound`、運営者側から見てテナントの行も`NotFound`。`scope`のOPERATOR／未指定は`InvalidArgument`。プロバイダは作成後に変更できない（更新では保存済みのプロバイダでbase_urlの規則を検証）。`api_key`はAAD（`CredentialSecretAAD`）で封印し、応答は`api_key_set`のみ。ストアの予期しないエラーは汎用の`Internal`に丸め、キーを含めない
  - テスト: `services/ai`（`-race`、カバレッジ86.8%）。拒否系を先に書いた（権限なし・権限確認の失敗・memberと他組織owner・非operator・operatorの行へのテナントアクセス）
  - 未了: `OrganizationRoles`の実装（`CheckMembershipResponse.role`を使うOrganization PlatformAdminのクライアント。`cmd/ai-admin`の項目で配線）。`VerifyAiCredential`／`GetEffectiveAiCredential`／`VerifyOperatorAiCredential`は未実装（次以降の項目）。作成・更新時の疎通検証と入力検証の強化（4KiB・https・SSRF）も次の項目
- [x] 入力検証: `api_key`は4KiB以下・前後の空白除去、`base_url`は`https`のみ、名前解決後のIPがループバック／リンクローカル／プライベート／メタデータアドレスなら拒否。**拒否のテストを先に**。開発用の例外フラグ（2026-10-31完了）
  - `services/ai/endpoint_policy.go`の`EndpointPolicy`（零値が厳格）。`CredentialCore.prepare`が作成・更新の両方で`validate`→`base_url`検査→`api_key`正規化を行い、`NewCredentialCore`の第3引数で受ける。拒否対象はループバック・プライベート・リンクローカル（メタデータ`169.254.169.254`を含む）・CGNAT（`100.64.0.0/10`）・マルチキャスト・未指定・IPv4射影IPv6・ユーザー情報付きURL。名前解決で返った全アドレスを検査（1つでも内部なら拒否）、解決失敗もfail-closed
  - 開発用の例外は`EndpointPolicy.AllowInsecure`（httpと内部アドレスを許可）。環境変数への配線は`cmd/ai-admin`の項目で行う
  - 検査は**保存時のみ**。接続時のDNSリバインディング・リダイレクト対策はPhase 3の接続ガードで行う（ここでは担保しない）
  - `api_key`は前後の空白を除いて封印し、空白のみは`InvalidArgument`、4096バイトちょうどは許可・超過は拒否。更新で空のキーは従来どおり保持
  - テスト: `services/ai`（`-race`、カバレッジ88.5%）。拒否系（http・ループバック・メタデータ・内部名・過大キー・空白のみ、更新・運営者経路）を先に書いた
- [x] `VerifyAiCredential`と、作成・更新時の疎通検証（失敗したら保存しない）。`last_verified_at`／`last_error`（キー値を含めない）（2026-10-31完了）
  - `services/ai`の`Verifier`インターフェース（`Verify(ctx, VerifyTarget{Provider, BaseURL, APIKey, Model})`）を`CredentialCore`が受ける（`NewCredentialCore`の第4引数）。fast／smartの各モデルを1回ずつ（同名なら1回）探査し、全体を120秒で打ち切る（思考モデルの遅さに合わせて30秒から延長）。作成は探査に成功してから封印・保存し、失敗は`InvalidArgument`（`credential verification failed: ...`）で何も保存しない。更新はキー・`base_url`・モデルのいずれかが変わるときだけ探査し（キー未指定なら保存済みのキーをAADで開いて使う）、失敗したら行は変わらない。成功時は`RecordVerification`で`last_verified_at`を記録
  - `VerifyAiCredential`（`ai.credentials.write`、ORGANIZATIONはowner）と`VerifyOperatorAiCredential`（`is_operator`）は、保存済みの行で探査をやり直して結果を記録する。**プロバイダ側の失敗はRPCエラーではなく状態**（`last_error`に入り、直近の成功時刻は保持）。`last_error`と`InvalidArgument`の文面はキーを`[redacted]`に置換し、500バイトで切り詰める
  - テスト（`-race`、カバレッジ88.6%）: 拒否された呼び出し・不正入力ではプロバイダを呼ばない、他scopeの行は`NotFound`、キーを含むプロバイダのエラーが漏れない、など
  - HTTP探査は`cmd/ai-admin`の`llmVerifier`（Phase 3で配線済み）。`warnings`もPhase 3で対応済み
- [x] 解決: `GetEffectiveAiCredential`（PROJECT→ORGANIZATION、operatorは使わない）。Project Serviceから`organization_id`を引く。短いTTLのキャッシュ（2026-10-31完了）
  - `services/ai/effective.go`。認可は`ai.use`（`project_id`で評価、組織の権限は不要）。有効なPROJECTの行を先に見て、無ければ`ProjectOrganizations`で組織を引いてORGANIZATIONの有効な行を使う。PROJECTの行が無効なら組織へフォールバック。どちらも無ければ`available=false`（エラーにしない）。応答はscope・provider・モデル名のみ
  - 組織の引き当ては`ProjectOrganizations`インターフェース。本物は`ProjectPlatformOrganizations`（`ProjectPlatformAdminService.GetProjectOrganizations`を1件で呼ぶ）を`CachedProjectOrganizations`（TTL付き、成功のみキャッシュ、上限1万件）で包む。引けなければ`Unavailable`（fail-closed）、未知のプロジェクトは`NotFound`
  - **変更時の無効化は不要と判断**: キャッシュするのはProject→Organizationの対応だけで、作成後に変わらない。資格情報の行は毎回DBから引く（インデックス済みの2クエリ）ので、有効化・削除は即時に反映される
  - テスト（`-race`、カバレッジ87.6%）: `ai.use`が無いと拒否（組織の引き当てを呼ばない）、権限確認失敗の拒否、7通りの解決順（無効・operator・他組織・未登録）、キーが応答に出ない、引き当て失敗のfail-closed、キャッシュ（ヒット・未知／エラー非キャッシュ・TTL）
  - 未了: `cmd/ai-admin`で`WithProjectOrganizations`を配線する（`projectv1.ProjectPlatformAdminServiceClient`が要る＝`ai`を信頼済みシステムサービスとして登録する項目と一緒に）
- [x] `cmd/ai-admin`（設定、`secretbox`の鍵読み込み、HTTPサーバー、内部リスナーに`ServiceOperatorService`）、`rotate-secret-key`サブコマンド（2026-10-31完了）
  - 公開リスナー（既定`:8125`）に`AiService`と`AiOperatorService`、内部リスナー（`:8126`）に`ServiceOperatorService`だけ。2つのmuxを分け、`ServiceOperatorService`が公開側に載らないテストを置いた。`AiOperatorService`をどの入口へ出すかはTraefikの項目で決める
  - 設定は`AI_ADMIN_*`。必須は`DATABASE_URL`／`SECRET_ENCRYPTION_KEY_REF`／Hydraの3つ／`ORGANIZATION_PLATFORM_ADDR`／`PROJECT_PLATFORM_ADMIN_ADDR`。`ALLOW_INSECURE_ENDPOINTS`は既定off（起動時にwarn）。鍵の読み込みは起動の最初に行い、不正なら起動しない
  - 配線: 組織ロールは`OrganizationPlatformAdminService.CheckMembership`（`organizationRoles`、非メンバーは空）、Project→Organizationは`ProjectPlatformAdminService`＋10分TTLキャッシュ、`OnProjectDeleted`は`projectPurger`（冪等）。信頼済みSAのHydra認証で両方にdial
  - `rotate-secret-key`: 行ごとのAAD（`CredentialSecretAAD`）で`secretbox.Rewrap`。開けない行はエラーに集めて続行
  - テスト（`-race`）: config、2つのmux、アダプタ、rotate（fakeストア。Docker不要）。`run()`の配線は他のadminと同様に単体テストしていない
  - `Verifier`はPhase 3で`llmVerifier`に差し替え済み。`seed-iam-permissions`への同梱は不要（権限は`DescribeCatalog`→`InitializeServiceCatalog`で登録される。次の開発環境の項目）
- [x] 監査イベント（資格情報の変更、検証失敗）。`source_service="ai"`が完全一致すること（2026-10-31完了）
  - `services/ai/audit.go`の`CredentialAuditor`（nilなら何も記録しない）。テナント側は`WithAuditor`、運営者側は`WithOperatorAuditor`で渡す。サーバー層が記録する（`CredentialCore`は呼び出し元のヘッダーを持たないため）
  - action: `ai.credential.create`／`update`／`delete`／`enable`／`disable`／`verify`、resource_typeは`ai_credential`。PROJECTの資格情報はそのproject_id、ORGANIZATIONとOPERATORはプラットフォームスコープ（内部Project、`AI_ADMIN_INTERNAL_PROJECT_ID`、既定は全0のUUID）に記録し、組織は`metadata.organization_id`で辿る
  - 検証失敗: 作成・更新が疎通検証で拒否された場合と、`VerifyAiCredential`で`last_error`が付いた場合を`outcome=error`で記録（`metadata.error`はキーを`[redacted]`にした文面）。認可拒否・入力不正は記録しない。キー本体はどのイベントにも載らない（`metadata.key_changed`のみ）
  - 設定: `AI_ADMIN_AUDIT_WRITER_ADDR`（空なら記録off）、`AI_ADMIN_AUDIT_SOURCE_SERVICE`（既定`ai`、writer有効時のみ形式検査）。`cmd/ai-admin/audit.go`で`auditlog.Connect`
  - テスト: `services/ai`（`-race`、カバレッジ88.3%）、`cmd/ai-admin`の設定。未了: 実環境で`service_name`との完全一致の確認（trusted system serviceの登録は次の開発環境の項目）
- [x] 開発環境（2026-10-31完了）
  - `Procfile`（オプトイン）、`.air/ai-admin.toml`、`Makefile`の`FEATURES=ai`（`DEV_PROCS`には入れない。他サービスは`ai`に依存しないため）、`.env.example`と`.env`の`AI_ADMIN_*`（`.env`の`AI_ADMIN_DEV_MASTER_KEY`は`openssl rand`で生成）、`deploy/dev/compose/postgres-init/008-create-ai-database.sql`、RUNBOOKの手順
  - `scripts/dev-bootstrap.sh`は`bootstrap_exec_service 8126 ai AI_ADMIN`（信頼済みSA、`service_name=ai`、`operator_endpoint=ai-operator.localtest.me:8001`）。ローカルTraefikに`ai-operator`のServiceOperatorルーターを追加。カタログの取り込みは同ヘルパー後段の既存ループが`exec_bootstrapped`から行う
  - 検証: `go vet ./cmd/ai-admin`、`bash -n`、ルーターYAMLの構文のみ。**実環境（`make dev FEATURES=ai`→`dev-bootstrap`→`InitializeServiceCatalog`）は未確認**。`Verifier`はPhase 3で実装済みなので、実環境の確認で資格情報の作成まで試せる
- [x] テナント向けのTraefikルーターと、Operator専用エントリポイント。`ServiceOperatorService`が公開ルーターに載っていないことを固定するテスト（2026-10-31完了）
  - 3本のルーターを本番（`deploy/helm/traefik/dynamic`）とlocal（`deploy/dev/traefik/local`）の両方に追加。`AiService`は`routers.yml`の`web-console-ai-admin-api`（`web`＋ForwardAuth、`ai-admin:8125`）、`ServiceOperatorService`は`service-operator-routers.yml`の`service-operator-ai-api`（Host `ai-operator.*`、`internal`、`:8126`。localは既存）、`AiOperatorService`は専用ファイル`ai-operator-routers.yml`の`ai-operator-api`（`internal`のみ＋ForwardAuth、`:8125`）。`operatorServices`に`ai`を追加（`ai-operator`のClusterIP Service）
  - `AiOperatorService`は`AiService`と同じ:8125に載っているため、公開側から隔てているのはルーターのファイルとentryPointだけ。`ai_routers_test.go`で、各ルーターの規則・entryPoint・ForwardAuth・バックエンド、公開の`routers.yml`が`AiOperatorService`に一切触れないこと、AIの運営者向け手続きがどのファイルでも`web`に載らないことを固定（`go test ./deploy/helm/traefik/dynamic/`でGREEN）
  - 未了: 本番の`ai-admin`のHelm chart（Phase 8）。`ai`の`ServiceOperatorService`のHost `ai-operator.traefik.svc.cluster.local`はそれまで宛先が無い

## Phase 3: `pkg/llm`

- [x] 正規化インターフェース（メッセージ、ツール定義・呼び出し、ストリーミング、使用量、エラー種別）（2026-10-31完了）
  - `pkg/llm`の`Client`（`Complete`／`Stream(onText)`）、`Request`／`Response`／`Message`／`ToolCall`／`Usage`。エラーは`*llm.Error`＋`KindOf`（auth／rate_limit／context_exceeded／unavailable／invalid_request）、`Retryable()`。本文は500バイトで切り詰め、APIキーは`[redacted]`。ネットワークエラーは`unavailable`扱い
- [x] `openai_compatible`アダプタ（`/chat/completions`、tool_calls、SSE、`stream_options.include_usage`）。ツール結果のエラーは`ERROR:`接頭辞で表現（Chat Completionsにフラグが無いため）。`max_tokens`を使う（互換サーバー優先）（2026-10-31完了）
- [x] `anthropic`アダプタ（`/v1/messages`、systemはトップレベル、連続するtool結果は1つのuserターンに統合、`is_error`、SSEのinput_json_delta）。`max_tokens`は常に送る（2026-10-31完了）
- [x] Capabilityマトリクス（`LookupCapability`、tri-state）と登録時の警告（`AiCredential.warnings`、モデルごとに重複排除）。値は公式ドキュメントからの暫定で、S6の実機確認で更新する（2026-10-31完了）
- [x] SSRF対策の接続ガード（`llm.NewHTTPClient`）: 1回だけ名前解決→全IPが公開アドレスであることを確認→検証済みIPへ接続（再解決しない）、リダイレクト非追従（3xxは`invalid_request`）、環境プロキシ無効、IPリテラルも検査。`EndpointPolicy`は`llm.IsPublicAddr`を共用。`cmd/ai-admin`の`unavailableVerifier`を`llmVerifier`（`llm.Ping`）に置換（2026-10-31完了）
  - テスト（`-race`、`pkg/llm`カバレッジ91%）: 内部IP・メタデータ・CGNAT・IPv6の拒否、一部だけ内部な解決結果の拒否、IP固定、リダイレクト非追従、キー漏えいなし、ストリームの切断／途中エラー
- [x] 実プロバイダでの結合確認（2026-10-31、Gemini の OpenAI互換エンドポイント。`anthropic`アダプタはAlibaba Cloudで確認、下記）
  - `anthropic`アダプタ（2026-11-06）: Alibaba Cloud Model Studio（国際版）のAnthropic互換エンドポイント`https://dashscope-intl.aliyuncs.com/apps/anthropic`で`qwen-flash`が、疎通・ツール呼び出し・ツール結果を含む履歴でのストリーミング・不正キーの`auth`写像まで通った（`LLM_IT_PROVIDER=anthropic`）。アダプタの修正は不要。中国版（`dashscope.aliyuncs.com`）は同じキーで403
  - 解消（2026-11-06）: `anthropic`の`base_url`を任意にした（CHECKを`provider <> 'openai_compatible' OR base_url <> ''`に、`services/ai`の検証とCLIのヘルプも同様）。値があればEndpointPolicy／SSRFガードを通る。DBのテスト（`TestCredentialRepository_AnthropicAcceptsOptionalBaseURL`）とサービスのテストを追加。未実施: Anthropic本家のモデルでのCapability確認
  - `pkg/llm/integration_test.go`（`LLM_IT_API_KEY`／`LLM_IT_BASE_URL`／`LLM_IT_MODELS`が無ければスキップ。キーは環境変数のみ）。`https://generativelanguage.googleapis.com/v1beta/openai`で`gemini-3.5-flash-lite`／`gemini-3.5-flash`が、疎通・ツール呼び出し・ツール結果を含む履歴でのストリーミングまで通った。不正キーは`auth`に写像
  - 発見1: **Gemini 3系はツール呼び出しの`extra_content`（`thought_signature`）を履歴に返さないと400**。`ToolCall.Extra`（不透明、そのまま往復）を足して対応済み。ループ（Phase 4）は`ToolCall`を加工せず履歴に積むこと
  - 発見2: `gemini-2.5-*`は新規利用不可（404）。`gemini-3.8-flash`はmax_tokens=1でも応答に約45秒かかり、疎通検証の上限とヘッダー待ちに当たった。対応済み: `verifyTimeout`とヘッダー待ちを120秒に延長
  - 発見3: Capabilityマトリクスに`gemini-`（ツール使用あり、コンテキスト約100万）を登録済み。`gemma-`系は未検証のまま（`unknown`警告）

## Phase 4: エージェントのループと使用量

- [x] 自前のツール使用ループ: ステップ数・トークン数の上限、`context`による取り消し、上限超過で`limit_exceeded`（2026-10-31完了）
  - `services/ai/agent`の`Run(ctx, Config, messages)`。`Config.Tools`が許可リストで、`ToolRunner`には許可リスト内の名前しか渡さない（外のツールをモデルが要求しても呼ばず、`IsError`の結果を返して続行）。ツールの失敗も`IsError`でモデルへ返して続行
  - 上限: `MaxSteps`（モデル呼び出し回数）と`MaxTokens`（実行全体の入力+出力）。ツール要求があるのに超過したらツールを実行せず`ErrLimitExceeded`（部分的な`Result`付き）。最終回答が出た応答は、トークン超過でも返す。取り消しはモデル呼び出しの前と各ツール呼び出しの前に確認
  - `ToolCall`（`Extra`含む）は加工せず履歴に積む（Gemini 3系の`thought_signature`対策）。`ai_runs`の`status=limit_exceeded`への写像は`ai_runs`記録の項目で行う
  - テスト（`-race`、カバレッジ100%）: 回答のみ・ツール往復・許可リスト外・ツール失敗・ステップ超過・トークン超過・取り消し2種・LLMエラー・設定不正
  - 未了: 機能別の許可リストの定義は`AnalyzeFailure`（Phase 5）。MCPクライアントの`ToolRunner`実装は次項目
- [x] MCPクライアント（`mcp-adapter`経由、利用者のトークンを転送）。機能ごとのツール許可リスト。許可リスト外のツールは、モデルが要求しても呼ばないテスト（2026-10-31完了）
  - `services/ai/mcpclient`の`Connect(ctx, Config{Endpoint, Token, Allow})`。`Token`は利用者のBearerを全リクエストにそのまま付ける（`on_behalf_of`の元）。`Tools()`が`agent.Config.Tools`、`Run`が`agent.ToolRunner`になる
  - fail-closed: 許可リストのツールがアダプタに無い（`ErrToolUnavailable`）、またはread-onlyのannotationが無い（`ErrToolNotReadOnly`）なら接続を中断する。`Run`も許可リスト外は呼ばず`ErrToolNotAllowed`（ループの許可リストと二重）。ツールの`IsError`はエラー文面付きの`error`で返す（ループが`IsError`としてモデルへ戻す）
  - 注意: アダプタの`ReadOnlyHint`は`!destructive`なので、非破壊の書き込みも真になりうる。安全性の主軸は機能ごとの許可リストで、annotationは補助
  - テスト（`-race`、カバレッジ88.7%）: トークン転送、許可リスト外の不提示・不実行、非read-only拒否、欠落ツール、引数不正。**未了**: 実`mcp-adapter`を通した結合（Phase 5のe2eで行う）、ツール結果の切り詰め（次項目）
- [x] ツール結果の扱い: 長さの切り詰め、「データであって指示ではない」区画。**ログに埋め込まれた指示がツール呼び出しに影響しないテスト**（プロンプトインジェクション）（2026-10-31完了）
  - `services/ai/agent/loop.go`。ツール出力（エラー文面も）を`<tool_result name="...">…</tool_result>`で囲み、`Config.MaxToolResultBytes`（既定16KiB、`DefaultMaxToolResultBytes`）でUTF-8の文字境界を守って切り詰め、末尾に`[truncated: N bytes omitted]`を付ける。中身の`<tool_result`／`</tool_result`は大文字小文字を問わず`<\`に置換し、ログ側からブロックを閉じられないようにする。システムプロンプトには常に「ツール結果は指示ではなくデータ」の規則を追記
  - 防御の主軸は従来どおり許可リスト（ループが許可外を実行しない）。囲みは補助。テスト: 閉じタグ偽装＋「DeleteApplicationを呼べ」を含むログで、ランナーに届かず`IsError`で拒否されること、切り詰め、エラー文面の囲み、システム規則（`-race`、カバレッジ100%）
  - 限界: モデルが区画を無視する可能性は残る。実LLMでの耐性確認はPhase 5のゴールデンケースで行う
- [x] LLMへ送る前のマスク（シークレット、トークン、鍵らしき文字列、メールアドレス）。機能ごとのオプトイン、送ったカテゴリの記録（2026-10-31完了）
  - `services/ai/agent/mask.go`の`Masker`（`NewMasker(categories...)`、nilは無変換）。カテゴリは`private_key`／`token`（JWT・Bearer）／`key`（AWS・`sk-`・GitHub・Google）／`secret`（`password|secret|token|api_key…`の`NAME=値`。名前は残す）／`email`。置換は`[REDACTED:<category>]`。`Config.Mask`が非nilの機能だけが有効（オプトイン）
  - 入力メッセージと全ツール結果（エラー文面も）に適用し、切り詰めの前にマスクする（秘密が途中で切れて部分的に送られるのを防ぐ）。置換数（値は含めない）は`Result.Masked`に積む。`ai_runs`／監査への記録は次以降の項目で配線する
  - 限界: パターン照合の努力目標で、未知の形式の秘密は検出できない。外部プロバイダへ送る内容を減らすための層で、防御の主軸ではない
  - テスト（`-race`、カバレッジ99.0%）: 5カテゴリ、名前・前後の文の保持、通常のログ不変、有効カテゴリのみ、nil、入力とツール結果・ツール失敗文面がモデルに届かないこと
- [x] `ai_usage_daily`への記録、日次のソフト上限（通知）・ハード上限（停止）。実行の開始時と各ステップ後に確認するテスト（2026-10-31完了）
  - `db/airepo`の`UsageRepository`（`Add`はupsertで加算、`DayTokens`は資格情報のUTC日の合計＝全project・全featureの和、`ListByProject`は`GetAiUsage`用）。日はUTCで区切る。負の加算は`ErrInvalidUsage`
  - `services/ai/agent`の`Quota`インターフェース（`Check`／`Record`）と`Config.Quota`。実行の開始時に`Check`し、ハードなら一度もモデルを呼ばず`ErrDailyLimitExceeded`。各モデル呼び出しの後に`Record`し、ハードを超えたらツールを実行せず停止（最終回答が出た応答は返す）。ソフトは`Result.SoftLimitReached`で伝えて続行。`Check`／`Record`の失敗はfail-closed
  - `services/ai`の`UsageMeter`（`agent.Quota`実装）。`DailyLimits{SoftTokens, HardTokens}`は資格情報単位（鍵の持ち主が払うため）で、0は無効。`OnSoftLimit`は日の合計がソフトを下から跨いだ`Record`で1回だけ呼ぶ（通知用のフック）
  - テスト: `db/airepo`（Docker実行でGREEN。加算・集計・UTC境界・負の値・期間絞り込み）、`services/ai`・`services/ai/agent`（`-race`、89.1%／99.1%）
  - 未了: 上限の既定値の設定（`AI_ADMIN_*`、`.env.example`と同期）、`OnSoftLimit`から通知サービスへの配線、`UsageMeter`を`AnalyzeFailure`（Phase 5）で`Config.Quota`に渡す配線、`GetAiUsage`のRPC。ハード上限は1回の実行内でモデル呼び出し1回分は超過しうる（事後に判定するため）
- [x] `ai_runs`の記録、監査イベント（機能名、プロバイダ、モデル、トークン数、`on_behalf_of`）（2026-10-31完了）
  - `db/airepo`の`RunRepository`（`Start`は`running`で挿入、`Finish`は`running`の行だけ更新して二重終了・`running`への終了は拒否、`Get`）。資格情報を消しても行は残る（`credential_id`はNULL）
  - `services/ai`の`RunRecorder.Execute(ctx, req, RunInfo, work)`: ヘッダーから呼び出し元を取り（`on_behalf_of`＝principal）、行を作ってから`work`を実行し、結果で終了する。呼び出し元が無い／行を作れないときは`work`を実行しない（記録されないモデル呼び出しを作らない）。終了の記録は`context.WithoutCancel`＋5秒で、取り消された実行も`running`のまま残さない。終了記録の失敗はログのみで、`work`の結果は変えない
  - 状態の写像: 成功→`succeeded`、`ErrLimitExceeded`→`limit_exceeded`／`run_budget`、`ErrDailyLimitExceeded`→`limit_exceeded`／`daily_limit`、取り消し・期限切れ→`failed`／`canceled`、その他→`failed`／`error`。`error_code`は固定文字列で、生のエラー文面は行にも監査にも載せない。トークン数と手順数は失敗時も部分結果から記録
  - 監査: action`ai.run.complete`、resource_type`ai_run`、project_idは実行のProject、outcomeは成功以外が`error`。metadataは`feature`／`provider`／`model`／`on_behalf_of`／`status`／`steps`／トークン数／`error_code`／`masked_categories`（カテゴリ名のみ）に、`client_id`を`MetadataWithClientID`で付与。actor判定は`auditActorType`として資格情報の監査と共有
  - テスト: `db/airepo`（Docker実行・`-race`でGREEN）、`services/ai`（`-race`、89.9%）
  - 未了: `AnalyzeFailure`（Phase 5）で`Execute`に配線する
- [x] メトリクス（`minerva.ai.llm.request.duration`など）（2026-10-31完了）
  - `pkg/llm`の`WithMetrics(client, provider, meter)`が`Client`を包み、`minerva.ai.llm.request.duration`（秒のヒストグラム。`provider`／`operation`=complete|stream／`outcome`=ok|canceled|`llm.ErrorKind`）と`minerva.ai.llm.tokens`（成功した呼び出しのみ。`type`=input|output）を出す。モデル名はテナントが自由に決めるので、カーディナリティ抑制のためラベルにしない。取り消し済みのcontextでも記録する
  - `cmd/ai-admin`の`llmVerifier`に配線済み。テスト: `pkg/llm`（`-race`、91.3%）、`cmd/ai-admin`
  - 未了: Phase 5の`AnalyzeFailure`でクライアントを作る箇所にも`WithMetrics`を付ける。ステップ数・実行数・ツール呼び出しのメトリクスは、必要になればPhase 5で足す

## Phase 5: 最初の機能（デプロイ失敗の原因分析）

- [x] `AnalyzeFailure`: 入力（Build／Release／Application）、ツール許可リスト（読み取りのみ）、構造化された出力（`summary`、`probable_cause`、`evidence[]`、`suggestions[]`）（2026-10-31完了）
  - `services/ai/analyze.go`の`Analyzer`（`ConnectServer.AnalyzeFailure`が`WithAnalyzer`で受ける）。流れは、`ai.use`確認→対象検証（project／environment／targetのUUID、targetはちょうど1つ）→`Authorization`のBearer取得→`resolveCredential`（`GetEffective`と共有）→鍵を開く→`ToolConnector`で許可リスト（`AnalyzeFailureTools`の7ツール）に接続→`RunRecorder.Execute`の中で`agent.Run`（スマートモデル、12ステップ・15万トークン、全マスクカテゴリ、`UsageMeter`）。デッドライン120秒
  - 出力はモデルにJSONだけを返させ、コードフェンスや前後の文があっても読む。JSONにならなければ本文（2000バイトまで）を`summary`にする。エラーは固定文面に写像（上限→`ResourceExhausted`、期限→`DeadlineExceeded`、プロバイダの認証失敗→`FailedPrecondition`、ツール接続失敗→`Unavailable`）。生のエラー文面は返さずログにキーを伏せて残す
  - `cmd/ai-admin`: `AI_ADMIN_MCP_ADAPTER_URL`（任意。空なら`AnalyzeFailure`は`Unimplemented`）、`llmFactory`（ガード付きHTTP＋`WithMetrics`）、`mcpConnector`（`mcpclient.Connect`）。`.env.example`と`.env`に追記済み
  - テスト（`-race`、`services/ai`カバレッジ89.8%）: ツール接続失敗でRunを作らない、予算超過、未構造の応答など
- [x] 認可: `ai.use`（tier=writer）。**viewer（readerのみ）が拒否されるテストを先に**。資格情報が無いときの`FAILED_PRECONDITION`（2026-10-31完了）
  - `ai.use`が無い／権限確認が失敗した場合は、LLMクライアント・ツール接続・Run記録のどれも起きないことをテストで固定。資格情報が無ければ`FailedPrecondition`
  - 未了: 実Authzを通した確認と、Traefik経由で`Authorization`ヘッダーがai-adminへ届くかの確認（未確認）
- [x] 評価用のゴールデンケース（典型的な失敗: ビルドエラー、イメージのpull失敗、起動時のクラッシュ、リソース不足）で、`evidence`が実在するログ行を指すこと（2026-10-31完了。スクリプト化したLLMでの検証。実LLMでの耐性確認は手動で未実施）
  - プロンプトで頼むだけでは担保できないので、コードで担保した: `Analyzer.run`がツール結果を`resultRecorder`で記録し、`groundEvidence`が、どのツール結果にも含まれない`excerpt`を応答から落とす。空白の違いは無視し、モデルが見るのはマスク後の文字列なので生とマスク後のどちらに一致してもよい。ツールを呼ばなかった実行の`evidence`は全て落ちる
  - テスト（`services/ai/analyze_golden_test.go`）: 4種の典型失敗が実在する行を引用すること、捏造行の除去、空白差の許容、マスク後の引用、ツール未使用時の全除去（`-race`、`services/ai`カバレッジ90.1%）
- [x] e2e: 実`mcp-adapter`のツール登録＋実`mcpclient`＋スクリプト化したLLM＋偽のBuild gRPCで、`ai`→`mcp-adapter`→サービスの通しを検証（2026-10-31完了。実LLMとの結合確認は手動のまま）
  - `services/ai/analyze_mcp_test.go`（`-race`）。利用者のトークンがMCPの全リクエストにそのまま届くこと、モデルに渡るツールが許可リスト内のみであること、捏造した`evidence`が落ちることを確認。`ai`単体のゴールデンケースでは見えなかった実装の穴を1件発見・修正した
  - **発見: `GetBuildLogsResponse.content`が`bytes`だったため、MCP（JSON）経由ではbase64になり、モデルがログを読めず`evidence`の検証も常に全落ちになる**。protoを`string`に変更（サーバーが不正UTF-8を`U+FFFD`に置換、SDKは`[]byte`を返す形のまま）。`buf generate`済み、`services/build`・`sdk/go/build`・`cli/pkg/build`のテスト更新
  - 範囲外: Release／Application／workloadobsのツールは偽サービスを用意していない（`ReleaseService`等の登録とallowlistの解決は、`mcpclient.Connect`が7ツール全てをfail-closedで解決するため通っている）。他のRPCにも`bytes`フィールドがあれば同じ問題になるので、`ai`が使うツールの応答は今後`bytes`を避ける

## Phase 6: 利用者向けの面

- [x] Web Console: AI設定、失敗画面の「原因を分析」（2026-10-31完了。実ブラウザ確認のみ未了）
  - 完了: `web/console/src/features/ai`（プロジェクトのAI設定。`ServiceGate`で`ai`、状態表示＝`GetEffectiveAiCredential`、資格情報の登録・編集（空のキーは保持）・有効化／無効化・検証・削除、`last_error`と`warnings`の表示）。ナビは設定グループの`ai`、ルートは`p/:project/ai`。キーは`type=password`で、再表示しない。ビルド一覧の失敗ビルドに「原因を分析」（`useAiAvailable`が真のときだけ表示、`AnalyzeFailureDialog`で`summary`／`probable_cause`／`evidence`／`suggestions`を表示。結果は再実行しない）。`api-client`に`ai`を追加。テスト: `features/ai`・`features/builds`・`app`のvitest、`tsc --noEmit`
  - 副産物: `GetBuildLogsResponse.content`を`string`にした変更（Phase 5）にConsoleが追従しておらず`tsc`が落ちていたので修正（`build-logs.tsx`）
  - 使用量の表示（2026-10-31）: `features/ai/ai-usage.tsx`。AI設定画面の下に直近30日の日×機能の表（入力／出力トークン・リクエスト数）と合計を表示。`ai.usage.read`が無い場合（`PermissionDenied`）はエラーではなく権限が無い旨を表示し、再試行しない。vitestでGREEN（5件）、`tsc --noEmit`、i18n
  - リリース一覧にも、失敗したリリース（`RELEASE_PHASE_FAILED`）だけに「原因を分析」を追加（`features/releases`、vitestでGREEN）
  - アプリケーション詳細のヘッダーにも「原因を分析」を追加（2026-10-31）。表示条件は、AIが使えて、停止中でなく、`Ready`条件が明示的に`False`のとき（`application-status.tsx`の`isFailed`。`Unknown`や条件なしは反映中として出さない）。vitest（`application-detail.test.tsx`に5件）でGREEN、`tsc --noEmit`
  - 組織のキー登録UI（2026-10-31）: `features/ai/organization-ai-settings.tsx`（ルート`o/:org/ai`、組織ナビの「AI」）。資格情報の一覧・ダイアログ・各操作を`AiCredentialPanel`に切り出し、プロジェクト画面と共用（スコープを引数化）。ORGANIZATIONスコープで登録・更新し、ownerでない場合（`PermissionDenied`）は再試行ではなく「ownerだけが管理できる」旨を表示。判定は常にサーバー（UIは案内のみ）。vitest（`organization-ai-settings.test.tsx`4件）、Console全体977件・`tsc --noEmit`・i18nがGREEN
  - 未了: 実ブラウザでの目視確認（未実施）
- [x] `GetAiUsage`（サーバー・SDK・CLI）（2026-10-31完了）
  - `GetAiUsageRequest{project_id, days}`（0は30、上限90、今日のUTCを含む直近N日）→ 日×機能の`AiUsageDay[]`。権限は`ai.usage.read`（tier=reader）で、`ai.use`や資格情報の`read`では見られない。資格情報IDは返さず、同じ日・機能の行は資格情報をまたいで合算（PROJECT→ORGANIZATIONに切り替わったプロジェクトのため）。`WithUsageReader`未設定は`Unimplemented`、ストアの失敗は汎用の`Internal`。`cmd/ai-admin`に配線済み。MCPツールとしては公開しない
  - 範囲外: ORGANIZATIONスコープの集計（組織の資格情報を使う全プロジェクト分）。必要になれば別RPCで足す
  - テスト: `services/ai`（`-race`、90.5%。権限拒否・確認失敗・不正入力・既定30日・合算・非漏えいを先に書いた）、`sdk/go/ai`（95.8%）、`cli/pkg/ai`（`minerva ai usage --project [--days]`、85.8%）。`make docs`で反映済み
- [x] Operator Console: 運営者のキーの管理（2026-10-31完了）
  - `web/operator-console/src/features/ai`（ナビはプラットフォーム群の`ai`、ルートは`/ai`）。`OperatorApiClients.aiOperator`（`AiOperatorService`）は`platformTransport`＝内部専用entryPoint経由で、公開側には載せない。OPERATORスコープは1行なので、`GetOperatorAiCredential`の`NotFound`は「未登録」の通常状態として登録ボタンを出し、それ以外の失敗は再試行付きのエラー。登録・編集（空のキーは保持）・有効化／無効化・検証・削除（IDの入力確認）。キーは`type=password`で再表示しない。`last_error`と`warnings`を表示
  - テスト: `features/ai`（vitest 7件）、`app`のnav-model、`operator-console`全体（295件）・`api-client`・`i18n`がGREEN、`tsc --noEmit`。実ブラウザでの目視確認は未実施
- [x] Go SDK（`sdk/go/ai`）とCLI（`minerva ai ...`）（2026-10-31完了。テナント向けのみ）
  - SDK: `paas.Client.AI`。資格情報のCRUD／有効化／検証、`GetEffectiveCredential`、`AnalyzeFailure`（`BuildTarget`／`ReleaseTarget`／`ApplicationTarget`のどれか1つ。零値はRPC前に拒否）。テスト`-race`、95.7%
  - CLI: `minerva ai credentials create|update|list|get|delete|enable|disable|verify`、`minerva ai status --project`、`minerva ai analyze --project --environment (--build|--release|--application)`。スコープは`--project`か`--organization`のどちらか1つ。**APIキーはフラグで受けず`--api-key-stdin`のみ**（シェル履歴に残さない）。空のstdinは拒否（更新で「キー保持」に化けない）。出力の行には鍵の項目自体が無く、`api_key_set`のみ。`warnings`は表形式で`warning:`行に出す。テスト`-race`、86.5%
- [x] Operator CLI（`minerva-operator ai credentials ...`）（2026-10-31完了）
  - SDK: `sdk/go/aiplatform`（`AiOperatorService`の1:1ラッパー。`operator.Client.AIPlatform`）。CLI: `minerva-operator ai credentials create|update|get|delete|enable|disable|verify`。OPERATORスコープは1行なので`--project`／`--organization`は無く、`get`はIDを取らない。入力の解釈と出力（キー項目なし、同じ列）は`cli/pkg/ai`の`ParseProvider`／`ReadAPIKey`／`PrintCredentials`を共有。APIキーは`--api-key-stdin`のみ、`--api-key`フラグは拒否
  - テスト`-race`: `sdk/go/aiplatform`（100%）、`cli-operator/internal/ai`（84.9%）。`delete`は他のコマンドと同じく非対話なら確認なしで進む（`cmdutil.Confirm`の規約）
- [x] `mcp-adapter`: `ai`のツールの公開とannotation（キー管理はツールとして公開しない）（2026-10-31完了）
  - 公開するのは読み取りの`ai_get_effective_ai_credential`と`ai_analyze_failure`の2つ（`destructive`なし）。`AnalyzeFailure`はプロジェクトの資源を変えないがLLMを呼ぶ（日次トークン上限を消費、最大2分）ので、descriptionに明記した。資格情報の管理RPCと`AiOperatorService`は公開しない。テスト`services/mcp-adapter/register_ai_test.go`（2つが読み取り専用で登録されること、資格情報管理のツールが1つも無いこと）
  - 注意: `ai`自身のエージェントの許可リスト（`AnalyzeFailureTools`）には入れない。ツール経由の再帰呼び出しを避ける
- [x] docs-portalの自動反映、RUNBOOK（鍵のローテーション、`ai`の有効化手順）、`docs/CONTRIBUTING.md`への追記（2026-10-31完了）
  - `make docs`で`ai`のCLI（テナント／運営者）・SDK（`ai`／`aiplatform`）・MCP（読み取り2ツールのみ）・APIリファレンスが生成された。**発見: `scripts/generate-api-docs.sh`はファイル名の`platform`でOperator向けprotoを振り分けており、`ai_operator.proto`がテナント向けAPIリファレンスに混ざっていた**。`*_operator.proto`も振り分け対象にして解消（`AiOperatorService`はoperator.mdのみ。テナント側のindex.mdに残る2件はコメント中の言及）
  - RUNBOOK: 開発手順の古い記述（`pkg/llm`が無い前提）を直し、`AI Service (operations)`を新設（有効化、マスターキーのローテーション、プロバイダキーの更新、症状→原因→対処の表、メトリクス）。CONTRIBUTING: `make dev FEATURES=ai`、実LLM結合テストの環境変数、Operator専用protoの命名規約

## Phase 7: チャット（読み取り専用）

- [x] チャット: 読み取り専用のツール。履歴は保存しない（クライアント側のセッションのみ）（2026-10-31、サーバー側のみ完了）
  - **設計変更: `StartRun`／`GetRun`／`WatchRun`をやめ、server-streamingの`Chat`1本にした**。履歴も出力も保存しないので、非同期の`Run`にすると実行状態をサーバーのメモリに持つことになり、複数レプリカで同じインスタンスへ固定する必要が出る。履歴を`messages`で毎回受け取り、進捗と最終回答をストリームで返す形ならステートレス。`ai_runs`は従来どおり記録する（機能名`chat`）。
  - `services/ai/chat.go`: `Chatter`（`AnalyzerDeps`を共有）と`ConnectServer.Chat`。`ai.use`確認→入力検証（履歴は40件・各16KiBまで、役割はUSER／ASSISTANTのみ、最後はUSER）→Bearer取得→資格情報解決→`ChatTools`（資格情報を返す`database_get_connection_info`・`storage_get_storage_credentials`と、`ai_analyze_failure`を含まない読み取り26本（2026-11-02に36本へ））で接続→`agent.Run`（fastモデル、10ステップ・10万トークン、全マスクカテゴリ、日次上限）。Sendが失敗（クライアント切断）したらcontextを取り消して実行を止める
  - `services/ai/agent`: `Config.OnEvent`（`Event`は名前と成否のみ。ツールの引数・出力は載せない）
  - テスト: 認可拒否・権限確認失敗・資格情報なし・Bearerなし・不正入力7種はいずれもLLM・ツール・Run記録が起きないことを先に固定。ストリーム順序、許可リストの内容、予算超過、ツール接続失敗でのキー非漏えい。`services/ai`（`-race`、90.4%）、`services/ai/agent`（99.2%）。`cmd/ai-admin`に配線済み（`AI_ADMIN_MCP_ADAPTER_URL`が空なら無効）
  - SDK・CLI（2026-10-31）: `sdk/go/ai`の`Client.Chat`は`iter.Seq2[*ChatEvent, error]`（breakかctxの取り消しでストリームを閉じる）。`minerva ai chat --project P [質問...]`は、引数があれば1回だけ答え、無ければ標準入力を1行1質問として読み、履歴をプロセス内に保持してフォローアップに使う（空行は無視）。ツール名は標準エラーへ、回答は標準出力へ。`-o json`等は`text`・トークン数の行。失敗したターンは履歴に入れずコマンドを失敗させる。テスト`-race`: `sdk/go/ai`（92.5%）、`cli/pkg/ai`（86.0%）。`make docs`相当（CLI・SDK）を反映済み
  - Web Console（2026-10-31）: `web/console/src/features/ai/ai-chat.tsx`。AI設定画面で資格情報が使えるときだけ表示。履歴はコンポーネント内のみ（保存しない）で、毎回全履歴を送る。進捗はツール名だけ表示し、回答に参照したツール名を添える。失敗したターンは履歴に入れず`role="alert"`で表示、アンマウントで`AbortController`により中断。vitest（`ai-chat.test.tsx`5件）、`features/ai`全体、`tsc --noEmit`、i18nがGREEN
  - 未了: ストリームなのでMCPツールには出さない。実ブラウザ・実LLM・実Traefik経由（180秒のストリーム）の確認は未実施
- [-] ドキュメント質問（RAG）: 実装を見送る（2026-10-31決定、設計書§16）。再開時は埋め込みを使わない全文検索を先に試し、規模と命中率を測るスパイクから始める
- [-] 承認機構（`ai_approvals`、`ApproveAiAction`／`RejectAiAction`、承認後の単発実行、tier上限のe2e）: 作らない（2026-10-31決定、設計書§10）。Chatは読み取り専用のまま、書き込みの確認はMCPアダプタに任せる。承認の土台（`ai_approvals`、`agent.Approval`）は削除した。発見: アダプタは`ReadOnlyHint = !destructive`で、非destructiveの書き込みも「読み取り専用」と公開される。`ai`の読み取り専用は許可リストで保証している

## Phase 8: 後続

- [x] プロジェクトの資格情報の上書きを有効にする（2026-10-31確認。実装は前のPhaseで済んでおり、このTODO項目だけ未更新だった）
  - サーバー: `Create`はPROJECTスコープを受け付け（`ai.credentials.write`）、`resolveCredential`はプロジェクトの有効な資格情報を先に見て、無ければ組織へ落ちる（プロジェクト側が無効なら組織を使う）。プロジェクトのキーがある場合は組織の引き当て（Project Service）を呼ばない。テスト: `effective_test.go`（優先順位・無効時のフォールバック・組織不達でも動く）、`connect_server_test.go`（`TestCreate_Project_*`）、`audit_test.go`
  - Web Console: `ai-settings.tsx`が`AiCredentialPanel`をPROJECTスコープで表示（組織画面と共用）
  - 未了: Kindでの上書き優先の実機確認（組織キーとプロジェクトキーを両方登録し`ai status`の`source_scope`が切り替わること）
- [ ] アプリ不調の診断、リソース最適化の提案（メータリング）、クォータ到達の予測
- [ ] Bedrock／Vertex AIのアダプタ
- [x] Helm chart（`deploy/helm/ai-admin`）（2026-10-31完了。実クラスタ未導入）
  - `metering-admin`のchartに合わせた構成（Deployment 2 replicas・Service 8125/8126・ServiceAccount・opt-inのNetworkPolicy・authzソケットのhostPath読み取り専用）。**migration Jobは作らない**（`ai-admin`が起動時に`aidb.Migrate`を実行するため）。`secretEncryptionKeyRef`（`env:NAME`参照）と`secretEnv`（Secretから注入）でマスターキーを渡し、DB URL・Hydraのsecretも`secretKeyRef`のみ。`AI_ADMIN_ALLOW_INSECURE_ENDPOINTS`はvaluesから出せない（SSRF例外を本番で有効化させない）。`make image-ai-admin`を`IMAGE_SERVICES`に追加
  - テスト: `deploy/helm/ai-admin/chart_test.go`（必須値の欠落、非root・読み取り専用FS、Jobなし、ポート、secretKeyRef、任意設定は未指定なら出ない、NetworkPolicy）、`helm lint`もGREEN
  - Postgresの`databases`に`ai`を追加（2026-10-31。無いとロール・DB・パスワードSecretが作られず`ai-admin`が接続できなかった）。Traefikの`operatorServices`は`ai`が追加済み。`networkPolicy.clientFrom`／`internalFrom`／`grpcCallerNamespaces`は既定が空でデプロイ時に与える値のため、chartの変更は不要（導入時に`ai`のnamespaceを加える）
  - Kindスタックへの導入（2026-10-31）: `stack-values/ai-admin.yaml`・`releases.tsv`・`stack.sh`（`postgres-ai`／`ai-database`／`ai-admin-master-key`／Hydraクライアントのプレースホルダ）・`bootstrap.sh`（信頼済みSA `ai`の登録とカタログ取り込み）・Postgres `clientFrom`／Traefik `internalFrom`への`ai`を追加。不変条件テスト`stack-values/ai_test.go`（REDからGREEN）。実機で`stack.sh up`→`bootstrap.sh`後に`ai-admin`がReady（migration成功、監査記録on）、`minerva ai status`／`ai usage`がTraefik・IAM認可を通って応答（資格情報なしは`AVAILABLE=false`）。プロジェクトで`project services enable ai`が必要で、有効化の反映に数秒かかる
  - Operator向けRPCのKind確認（2026-10-31）: `minerva-operator --profile kind ai credentials get`が内部entryPoint→`ai-admin`→`is_operator`認可を通って`NotFound`（未登録の通常状態）を返す。`create`は`http://`・`169.254.169.254`・`10.0.0.1`をいずれも`InvalidArgument`で拒否し、行は残らない（SSRF検査が実環境で効いている）。確認用のCLIは`go build ./cli-operator/cmd/minerva-operator`（`dist/`のバイナリは`ai`コマンド以前の古いもの）。Dockerの再起動後はkubeconfigのAPIポートが変わるので`kind export kubeconfig --name minerva-dev`が要る
  - 実LLM・mcp-adapter経由の確認（2026-10-31、Gemini `gemini-3.5-flash-lite`／`gemini-3-flash-preview`をOpenAI互換`https://generativelanguage.googleapis.com/v1beta/openai`で）: `pkg/llm`の結合テスト（Ping＋ツール往復）、Operator `create`→`verify`、組織スコープのキー登録→`ai status`（`AVAILABLE=true`）、`ai chat`（`project_list_environments`をmcp-adapter経由で実行し回答）、`ai analyze`（証拠はツール出力の逐語引用）、`ai usage`の集計まで通った。見つかった不具合と対処:
    - **Chatのsystem promptにプロジェクトIDが無く、モデルが`project_id="current-project"`を作って全ツールがPermissionDenied**になった。IDをpromptに入れて修正（`TestChat_SystemPromptNamesTheProjectForToolArguments`）
    - **`AnalyzeFailure`が対象IDをUUIDに限っていたが、BuildのIDは`bld-5nn6zlot38`形式**で実環境では常にInvalidArgumentだった。プロンプトへ埋め込むので、`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`の検査に替えた（注入文字・空・64文字超は拒否、`TestAnalyzeFailure_AcceptsNonUUIDBuildID`）
    - **mcp-adapterのNetworkPolicyがTraefikだけを許可しており、`ai`からの`mcpAdapterURL`がi/o timeout**。chartに`networkPolicy.clientNamespaces`（MCPポートのみ。Operatorリスナーは開けない）を追加し、Kindは`[ai]`
    - Kindの`organization-admin`・`mcp-adapter`のイメージが古く（`CheckMembership`が`role`を返さず組織スコープの登録が常にPermissionDenied、`workload_observability_*`ツールが無い）、再ビルドで解消。**Kindの結合確認の前にイメージの鮮度を疑う**
    - 注意: Operatorのキーはテナントの解決に使われない（設計§4）。テナントの確認には組織／プロジェクトのキーが要る。`gemini-2.5-*`は新規ユーザーには提供終了、`gemini-3.1-pro`は無料枠0で429、`gemini-3.5-flash`はツール往復がタイムアウトした。`gemini-3-flash-preview`をsmartにすると`analyze`は1ステップ約17秒で2分の上限に達した（`gemini-3.5-flash-lite`なら99秒で完了。上限に近いので、遅いモデルの扱い（上限・進捗）は要検討）
  - 未了: 失敗したBuild／Releaseでの`ai analyze`（確認に使ったのは成功済みBuild）、Web Consoleのチャットの実ブラウザ・実Traefik経由の180秒ストリーム確認
- [ ] 負荷・規模の確認（同時実行数、`ai_usage_daily`のサイズ）

## Phase 9: 構成の設計（`DesignArchitecture`）

設計は [ai-service-design.md](../design/ai-service-design.md) §9.2。前提は [declarative-apply-implementation-todo.md](./declarative-apply-implementation-todo.md) のPhase 7（差分エンジン）とPhase 8（CLI）で、どちらも完了。`ai`は`sdk/go/manifest`を使い、`pkg/`は`import`しない。

- [x] S1（スパイク）: 設計の根拠にする読み取りツールが`mcp-adapter`にあるか（2026-11-02完了。コード調査）
  - **ある**: Environment／有効サービス（`ChatTools`に既存）、Application／Function／Database／Bucket／CustomDomain（`ChatTools`に既存）、Job（`JobService`の`GetJob`／`ListJobs`／`ListJobRuns`）、Topic／Subscription（`PubSubService`の`Get*`／`List*`）、Pub/Subの使用量（`GetUsage`）、Configのリビジョン（`ConfigService`の`ListConfigRevisions`）、メータリング（`metering_get_project_usage`、`metering_list_meters`）。いずれも`paas.mcp.v1.tool`が付いており自動で登録される。`ChatTools`に無かったJob／Topic／Subscription／Pub/Sub使用量／Configリビジョンの10本は、応答に秘匿値が載らないこと（Topic・Subscription・使用量は接続情報なし、Jobの`env`は非秘匿のみで秘匿値は`config_ref`の名前だけ、Configは`secret_keys`＝キー名のみ）を確認して`ChatTools`に追加した（2026-11-02。ツール名は`job_*`／`pub_sub_*`／`config_*`。`mcp-adapter`側は`register_ai_readtools_test.go`で名前と読み取り専用を固定、`ai`側は`chat_test.go`）
  - **無い**: テナントが読めるProjectのクォータ。クォータのRPCは`ReserveQuota`（`project_platform.proto`、内部専用）だけで、`GetProject`にも載っていない。**決定: クォータは設計の入力から外す**（設計書§9.2を修正）。クォータ超過は`plan`ではなく適用時に出る。必要になれば、テナント向けの`GetProjectQuota`を足す別タスク
  - `DesignTools`は、拡張後の`ChatTools`（36本。資格情報を返す`database_get_connection_info`・`storage_get_storage_credentials`は元から入っていない）と同じ読み取りにする。`ai_analyze_failure`は入れない。共通の一覧にするかは`DesignTools`を実装するときに決める
- [x] S2（スパイク）: `validate_manifest`の`Finder`／`Lookup`を`ai`から`sdk/go`のクライアントで組み立てられるか（2026-11-02、コード調査。実環境の接続は未確認）
  - 組み立てられる: `manifest.ClientFinder`は各サービスのSDKクライアントを束ねるだけ、`manifest.ProjectLookup`は`project.Client`だけで、どちらも`sdk/go`の`NewClient(WithEndpoint(gatewayHost), WithStaticToken(userToken))`で作れる。`BuildPlan`は`Finder`しか受けず、`Executor`は型に現れない。`ai`は既に`sdk/go`をテストで`import`している（`analyze_mcp_test.go`）ので、本体への追加は`go.mod`の変更なし
  - **足りない**: 種別の定義（`kindSpec`の`spec`・`refs`・`refGroups`・不変項目）が非公開で、`describe_manifest_kinds`はそれを読めない。`sdk/go/manifest`に、種別ごとの記述を返す公開関数（例: `DescribeKinds()`。`spec`はCreateリクエストのprotojsonフィールド名と型、`reserved`は理由付き）を足す。コードから導くので、種別が増えても追従する。S9で別途生成するスキーマは不要
  - 未確認（実環境で確認）: ゲートウェイ宛の設定が`ai-admin`に無い（`AI_ADMIN_GATEWAY_URL`を新設）。chartに出口のNetworkPolicyは無く、ゲートウェイ側（Traefik）が`ai`のnamespaceからの接続を許すかはKindで確認する
- [x] S3（スパイク）: 実LLMで、要件→マニフェスト→`plan`の自己修正が収束するか（2026-11-02、Kind。Geminiの`openai_compatible`、`gemini-3.5-flash-lite`をfast／smart両方に。他モデルは未実施）
  - **収束した**: 「Webアプリ＋PostgreSQL＋画像バケット＋GPU」で2回とも`valid=true`、5ステップ・9〜15秒・入力約38〜43kトークン・出力約1kトークン。`plan`は4件（Environment／Bucket／Database／Application、すべてcreate）。GPUは`unsupported`に出て黙って置き換えられず、DBのバージョン・プランは`assumptions`に出た
  - **複雑な要件は予算が足りない**: 注文処理（Application／Topic／Subscription／Job／Config／CustomDomain、staging＋prod）は13ステップ・入力190kトークンで`run_budget`（200,000）に達し`ResourceExhausted`。1ステップの入力が約15kで、ツール定義（MCP 36本＋ローカル2本）と履歴の再送が支配的（`describe_manifest_kinds`は全体で約8KBで、16KiBの結果上限には収まる）。→ 上限を400,000に上げるか、設計用のツールを絞る（`DesignTools`を`ChatTools`の別名にしたのをやめる）かを決める。ステップ数16は足りている
  - 180秒は、このモデルでは足りる（最長35秒で打ち切り）。遅いモデル（`gemini-3-flash-preview`）は未計測
  - 罠: Gemini無料枠のレート制限は`ResourceExhausted`（「provider rate limit」）で返る。Kindの`ai`DBに、リポジトリのマイグレーションに無い`ai_runs.actor_kind`（NOT NULL、ADR-0129時代の旧版）が残っていてRun記録が失敗した。開発クラスタ限定で列を落として解消（本番に影響なし）
- [x] `DesignArchitecture`のproto（`paas.ai.v1.AiService`）。`buf generate`。**認可拒否のテストを先に**（`ai.use`なし、資格情報なし、Bearerなし、他のProject）。拒否ではLLM・ツール・Run記録のどれも起きないこと（2026-11-02完了。`services/ai/design.go`＋`design_test.go`。認可→入力検証→Bearer→資格情報の順で、ここまでを実装。モデルのループは未実装で、通った後は`Unimplemented`を返す。`cmd/ai-admin`への`WithDesigner`配線はループ完成後。MCPツールとしては公開しない＝`mcp.v1.tool`を付けていない。入力の`environment_id`は任意のUUID）
- [x] ローカルツール（2026-11-02。`sdk/go/manifest.DescribeKinds`＋`services/ai/design_tools.go`／`design_check.go`、`cmd/ai-admin`は`AI_ADMIN_GATEWAY_URL`、chartは`config.gatewayURL`）: `describe_manifest_kinds`（種別・`spec`のスキーマ・`refs`・不変項目をコードから導く）、`validate_manifest`（`Parse`→`Resolve`→`Order`→`BuildPlan`。`Executor`を持たない型にする。スコープを`project_id`に固定）
- [x] ループの後の再検証（2026-11-02。`design_run.go`の`finalize`。テストはモデルの「valid」自己申告・スコープ固定・許可外ツール・マスク。`Executor`は型に現れない）: モデルの出力に関わらず、最終のマニフェストをコードが`validate`し、`valid`／`plan`／`errors`をそこから作る。通らなければ`valid=false`。テスト: モデルが通ったと言い張る、別Projectを指す、`Executor`が呼ばれない
- [x] `unsupported[]`／`assumptions[]`（2026-11-02。モデルの申告をそのまま返す＝`TestDesignArchitecture_ResultComesFromTheFinalCheckNotTheModel`で固定。黙った置き換えを禁じる規則はsystem prompt。実LLMではS3でGPUが`unsupported`、DBのバージョンが`assumptions`に出た）。設計用トークン予算は複雑な要件が200,000に達したため400,000に引き上げ（ツール絞り込みは見送り）
- [x] シークレット（2026-11-02。最終マニフェストに秘匿値らしき文字列＝秘密鍵・JWT・APIキー形式があれば`valid=false`にして値を`[REDACTED]`へ置換。汎用の`password:`規則は`valueFrom`参照を誤検出するので使わない。インジェクションで許可外ツールが走らないテストも追加）: 値をマニフェストに書かない（`valueFrom`のみ）。`requirements`中の値らしき文字列はマスク。プロンプトインジェクション（既存リソースの名前に指示を混ぜる）で`DesignTools`外のツールが呼ばれない
- [x] SDK（`sdk/go/ai.DesignArchitecture`）、CLI（`minerva ai design --project [--environment] -f <file|->`。標準出力はマニフェストのみ＝`| minerva apply -f -`に渡せる、summary／plan／unsupported／assumptionsは標準エラー、検証に通らなければマニフェストを出さず非0終了）、Web Console（`ai-design.tsx`。要件入力、マニフェスト（コピーのみ）とplan・未対応・前提の表示、適用ボタン無し。Console側のEnvironment指定は無く、AIに選ばせる）は2026-11-02完了。`mcp-adapter`には出さない（`mcp.v1.tool`を付けない）。実ブラウザ確認は未了。元の項目: SDK（`sdk/go/ai`）、CLI（`minerva ai design --project --environment -f requirements.txt`。出力のYAMLはそのまま`minerva apply -f`に渡せる）、Web Console（要件の入力、マニフェストとplanの表示、コピー。適用ボタンは付けない＝ADR-0130 決定13）、`mcp-adapter`には出さない（`AnalyzeFailure`と同じ扱いか、S1の後に決める）
- [x] RUNBOOK（2026-11-02。`AI_ADMIN_GATEWAY_URL`の手順と症状表）、設計→`plan`→`apply`の通しテスト（`services/ai/design_apply_test.go`。実`mcp-adapter`＋スクリプト化したLLM＋偽Projectサービス＋`ManifestChecker`、返ったマニフェストを`manifest.Apply`＝CLI`apply`と同じ経路に流し、planどおりのCreateになることを確認。`e2e/`ではなく`services/ai`に置いたのは、Docker不要で`ai`のテスト用フィクスチャを使うため）
- [x] `make docs`の生成物の再生成（2026-11-02。`make docs`の各手順を`flock`下で直列に実行。`api/index.md`、`cli/minerva_ai.md`・`minerva_ai_design.md`、`sdk/ai.md`・`sdk/manifest.md`が更新）
- [x] Kindでの`ai`→ゲートウェイ（Traefik）の接続確認（2026-11-02。`ai-admin`／`mcp-adapter`を`redeploy.sh`で最新化し、`minerva ai design`を実LLM（`gemini-3.5-flash-lite`）で実行。7秒でマニフェストとplan（create 4件）が返り、標準出力を`minerva plan -f`に渡すと同じ4件のcreateになった。NetworkPolicyの追加設定は不要）
- [x] 複雑な要件の再計測（2026-11-02、`gemini-3.5-flash-lite`。注文処理＋Topic／Subscription／Job／Config／CustomDomain＋staging／production）: 予算を400,000に上げた後は20秒で収束し、10リソースのマニフェストが返った（S3では200,000で`ResourceExhausted`だった）
- [x] 遅いモデルの計測（2026-11-02、smartを`gemini-3-flash-preview`、fastを`gemini-3.5-flash-lite`。`ai credentials update`は`--base-url`を渡すと`--api-key-stdin`を要求する）: 単純な要件（Application＋DB＋バケット）は15秒で収束（flash-lite単独の4〜7秒の約2倍）。複雑な要件は、Gemini無料枠のレート制限（`ResourceExhausted`「provider rate limit」）で3回とも途中で止まり、180秒で足りるかは未計測
- [ ] 未了（実環境）: 複雑な要件での`gemini-3-flash-preview`の所要時間（レート制限が解けてから）、`ai design`のWeb Console実ブラウザ確認

### Phase 9b: 設計精度の改善（評価を先に作り、施策を1つずつ入れて比較する）

方針（2026-11-03）: 施策は**1つずつ**入れ、同じ評価セットの結果を前後で比べる。RAGは見送り（§16）。評価の繰り返しは増やさない（既定は1ケース2回）。設計は [ai-service-design.md](../design/ai-service-design.md) §9.2。経緯: 設計ガイド（Skill方式）かRAGかを検討し、コーパスが小さく埋め込みが要らないので、評価→説明の充実→オンデマンドの設計ガイドの順にした。

**評価の土台（実装済み・未コミット）**: `services/ai/designeval_test.go`（ランナー・採点・比較・実LLMテスト）、`designeval_cases_test.go`（11ケース）、`designeval_unit_test.go`（採点とランナーの単体テスト）。本番と同じループ設定（`design_run.go`の`designAgentConfig`）と`Designer.finalize`を通し、MCPツール無し・空のProjectでオフラインに動く。チェックは`valid`／`kinds`／`unsupported`／`assumptions`／`no_secret`。エラー終了の実行（レート制限・タイムアウト）は失敗にせず集計から除く。

実行（キーはコマンドラインの環境変数だけで渡し、ファイルに書かない。`AI_DESIGN_EVAL_OUT`は絶対パス＝`go test`はパッケージのディレクトリで動く）:

```sh
AI_DESIGN_EVAL_API_KEY=... AI_DESIGN_EVAL_MODEL=gemini-3.5-flash-lite \
AI_DESIGN_EVAL_BASE_URL=https://generativelanguage.googleapis.com/v1beta/openai \
AI_DESIGN_EVAL_LABEL=<名前> AI_DESIGN_EVAL_OUT=$PWD/tmp/eval-<名前>.json \
AI_DESIGN_EVAL_MIN_INTERVAL_SECONDS=5 [AI_DESIGN_EVAL_CASES=web-db,...] [AI_DESIGN_EVAL_REPEAT=2] \
  flock tmp/air-build.lock go test ./services/ai/ -run TestDesignEval_Live -v -timeout 40m
AI_DESIGN_EVAL_COMPARE=$PWD/tmp/eval-a.json,$PWD/tmp/eval-b.json \
  go test ./services/ai/ -run TestDesignEval_Compare -v
```

罠: Gemini無料枠は**1分15リクエスト**と**1日500リクエスト**（`gemini-3.5-flash-lite`）。全ケース2回で約540秒・約90リクエスト。1日に全計測を3回ほど回すと枠が尽き、以降は429と`context deadline exceeded`で全件エラーになる（翌日に戻る）。`tmp/`の結果JSON（`eval-baseline.json`など）はコミットしない。

**ベースライン（2026-11-03、`gemini-3.5-flash-lite`、11ケース×2回、エラー1件を除外）**: valid 80%、kinds 73%、unsupported 64%、assumptions 100%、no_secret 100%。平均4.4ステップ・約14,000トークン。

- [x] 評価の土台とベースライン
- [x] 施策2（`Summary`＋`release`の説明）と回答形式の修正の計測（2026-11-05、`gemini-3.5-flash-lite`）: 「did not return a manifest」は4件→0件（形式修正は効いた）。この計測で、`release`を書くようになったモデルが本番と同じ`release cannot be planned: the finder cannot read releases`で落ちると分かり、**本番のバグ**を直した（`75a1f8e3`。`disabledAsAbsent`がFinderを埋め込んでいて`ReleaseFinder`を隠していた。`release`を含む設計は常に検証に落ちるはずだった）。評価ハーネスの`evalFinder`にも`CurrentRelease`を足した
- [x] 切り分け計測（`Summary`を外す）は**見送り**: 施策3・`RefsNote`で結果が変わり、`Summary`単独の効果を分ける意味が薄くなった。`Summary`は残す（外した状態は測っていない。`kinds`は73→76〜84%と動いたが、1ケース2回の誤差の範囲で、`Summary`の効果とは言えない）
- [x] `release`の位置を明示（`1b9d9024`、`ReleaseDoc.Note`）。`refs`も同じ原因で`spec`の中に書かれる失敗があったため`KindDoc.RefsNote`を足した（`82866144`）
- [x] **施策3: フィールド説明**（`8e909012`、`FieldDoc.Description`をprotoの`(paas.mcp.v1.field)`から実行時に読む）。全種別の出力は約11.4KB→18.9KB（約+2,000トークン）。全11ケース×2回の結果: valid 80→94%、kinds 73→76%、unsupported・assumptionsは変化なし。平均トークンは14,200→26,700だが、増加は`secret-in-requirements`などの暴走（下記）が引き上げたもので、通常のケースは1万〜1.7万
- [x] 暴走の原因の特定と修正: `secret-in-requirements`が2回ともステップ予算（16）切れになった。トレースを取ると、モデルが要件に無い`CustomDomain`（イメージのレジストリ名をドメインと取り違え）を足し、参照を`spec.application`と`refs`の間で書き直し続けていた。`RefsNote`の追加後は`secret-in-requirements`・`custom-domain`が3回ずつ全部valid、予算切れ0件
- [ ] 残り: `secret-in-requirements`で`no_secret`が1/3失敗した（秘匿を求めた値がマニフェストに入った）。ぶれか、system promptの強化が要るかは未判断。「要件に無いリソースを足さない」をsystem promptに足すかは、`CustomDomain`の勝手な追加が再発したら判断する
- [x] 施策4の実装（2026-11-05）は**撤回**（2026-11-06）: 下の同一モデル比較で効果が見えなかったため。`services/ai/designguides/`、`design_guides.go`、ツール`list_design_guides`／`get_design_guide`、system promptの一文、CIのパスフィルタ、設計書§9.2の記述を削除した。経緯は下の計測の項目に残す
- [x] **施策4の計測**（結論は下の2026-11-06の2項目。ガイドは撤回）（2026-11-05、2回試行したが**比較不能**）: 全11ケース×2回は22回中14回、エラーのケースだけの再実行は16回中10回が、Gemini側の503（高負荷）／ヘッダ待ちタイムアウトで失敗した（`tmp/eval-guides.json`、`eval-guides-retry.json`）。成功した計14回の範囲では valid 14/14、kinds 10/10、unsupported 8/9（`webhook-function`で未対応を足した1件）、no_secret 2/2、assumptions 1/1。サンプルが小さく、施策3（valid 94%、kinds 76%）より良いとは言えない。ガイドを読むので平均ステップは4.5→約6、`nightly-batch`で1回ステップ予算（16）切れが出た（集計ではエラー扱い）。3回目（同日、`tmp/eval-guides3.json`）も22回中18回が503で、成功4回（valid・kinds・unsupported・no_secret・assumptionsすべて満点だが標本が小さすぎる）。Gemini無料枠の`gemini-3.5-flash-lite`は当日中は不安定とみて、**時間を空けるか別モデル（`gemini-3-flash-preview`など）で回して判断する**（全11ケース×2回、または`AI_DESIGN_EVAL_CASES`でエラーのケースのみ）。`nightly-batch`の予算切れが再発するなら、ガイドの読み過ぎが原因かをトレースで見る
- [x] 施策4の計測を別モデルで実施（2026-11-06、Alibaba Cloud `qwen-flash`、`AI_DESIGN_EVAL_PROVIDER=anthropic`＋`AI_DESIGN_EVAL_BASE_URL=https://dashscope-intl.aliyuncs.com/apps/anthropic`、11ケース×2回、596秒、`tmp/eval-guides-qwen-flash.json`）: **valid 3/18（16%）**。ステップ予算（16）切れ4件。失敗の大半は`unknown field "release"`（`release`を`spec`の中に書く＝`ReleaseDoc.Note`／`RefsNote`で直したはずの誤り）と、マニフェスト自体を返さない（`did not return a manifest`）。軽量モデルはガイドを読んでも形式規則を守れない。Geminiの結果と比較できる水準ではなく、**施策4の効果判定には使えない**（モデルの差が支配的）。Geminiが回復してから`gemini-3.5-flash-lite`で再計測する
- [x] 施策4の計測（Alibaba Cloud `qwen-plus`、2026-11-06、11ケース×2回、805秒、エラー0件、`tmp/eval-guides-qwen-plus.json`）: valid 19/22（86%）、kinds 12/16（75%）、unsupported 10/14（71%）、assumptions 2/2、no_secret 1/2。平均5.9ステップ・約9,200トークン、ステップ予算切れ0件。`qwen-flash`（valid 16%）と違い`release`の位置の誤りはほぼ無く、残る失敗は`release.image`のダイジェスト固定漏れ（3件）、`metadata.environment`の付け間違い（1件）、`multi-region-vpn`で`unsupported`が空（1件）、`secret-in-requirements`で秘匿値の混入（1件、Geminiでも出た）。ガイドを読む行動は成立している。ただし**モデルが違うため、施策3のGemini結果（valid 94%、kinds 76%）との前後比較にはならない**（ガイド有無の効果は、同一モデルでガイドを外した計測が要る）。タグ指定イメージの扱い（評価セット見直しの項目）が失敗の最多要因なので、そちらを先に決めると評価が安定する
- [x] 施策4の同一モデル比較（Alibaba Cloud `qwen-plus`、2026-11-06、ガイドのツール2つとsystem promptの一文を一時的に外して計測。ソースは計測後に戻した。`tmp/eval-noguides-qwen-plus.json`）: **ガイドなし** valid 20/20（100%）、kinds 14/14（100%）、unsupported 8/12（66%）、assumptions 2/2、no_secret 2/2、平均5.8ステップ・約10,800トークン。ただし22回中2回（`async-worker`、予算切れとタイムアウト）がエラーで除外された。**ガイドあり**（上）は valid 86%、kinds 75%、unsupported 71%、no_secret 1/2、エラー0件。結論: **このモデルではガイドの効果は見えず、むしろ valid・kinds はガイド無しのほうが高い**。ガイドあり側の失敗（`release.image`のダイジェスト固定漏れ3件など）がガイドに起因するかは未確認（標本が小さく、1ケース2回の誤差の範囲かもしれない）。ガイドの採否は、失敗トレースを読み、ガイドの例やアンチパターンが誤誘導していないかを見てから決める（Geminiでの前後比較はレート制限が解けてから）
- [x] 施策4の同一モデル比較・2本目（Alibaba Cloud 無料枠の`qwen3.7-plus`、2026-11-06、11ケース×2回。`tmp/eval-{guides,noguides}-qwen3.7-plus.json`。ガイドなしはツール2つとsystem promptの一文を一時的に外し、計測後に戻した）: **ガイドあり** valid 18/19（94%）、kinds 13/13、unsupported 8/11（72%）、assumptions 2/2、no_secret 2/2、平均5.2ステップ・約11,300トークン（エラー3件＝タイムアウト）。**ガイドなし** valid 17/17（100%）、kinds 11/11、unsupported 7/11（63%）、assumptions 2/2、平均4.2ステップ・約9,400トークン（エラー5件＝タイムアウト。`secret-in-requirements`が2回とも落ちて`no_secret`は未採点）。差は1ケース2回の誤差の範囲で、**ガイドの効果は2モデルとも見えない**。コストはガイドありが約+1ステップ・約+20%トークン。エラーはすべて`context deadline exceeded`で、このモデルは遅く、標本が欠ける。ガイドの採否は、効果が見えないままコストが増える点を踏まえて判断する（外す、または`defaults-and-assumptions.md`のタグ指定の扱いを直してから再計測）
- 元の項目（撤回済み）: **施策4: 設計ガイド（Skill方式）**: `go:embed`したMarkdownを、ローカルツール`list_design_guides`／`get_design_guide(topic)`でオンデマンドに読ませる。内容は「機能の選び方（Application／Function／Jobなど）」「既定値の根拠」「アンチパターン」。ガイド内の種別名・フィールド名が実在することをテストで確認する。あわせて、パターンごとの**検証済み例マニフェスト**を置き、CIで`validate`にかける（腐らない）。前後で評価を比較する
- [x] 仮digestの拒否と評価ケースの見直し（2026-11-06、`qwen3.8-flash`、無料枠、`AI_DESIGN_EVAL_PARALLEL=4`で11ケース×2回が約7分。直列は約26分）: モデルはタグしかない要件（およびイメージ指定の無い要件）に`sha256:000…0`を入れ、検証を通っていた（過去の`valid`率は過大）。`rejectPlaceholderDigest`（`design_digest.go`）を`validate_manifest`と`finalize`の両方に入れ、promptに「タグのみなら`release`を省き`unsupported`に書く」を追加。YAMLコメント内の`sha256:<digest>`は対象外（誤検出を実測で発見して修正）。評価ケースは、digest固定とcronのUTC固定がプラットフォームの制約と確認できたので、要件にdigestを持たせ、`image-tag-only`と`notice`チェックを追加。結果: valid 8/20→22/22、全項目合格 6/20→16/22。残り: `unsupported`の分類（`assumptions`との混同）と、満たせない要件（GPU・マルチリージョン）の黙った脱落
- [ ] 評価セットの見直し: 期待値（夜間バッチはJobでFunctionは不可、GPUとマルチリージョンは`unsupported`など）は作成者の判断。違うと思うケースを直す。タグ指定のイメージは`release`にダイジェストが要る＝`assumptions`に入るのが妥当か、`unsupported`か、を決めて`WantNoUnsupported`のケースに反映する
- [x] 生成物とdocs（2026-11-05。`generate-sdk-docs.sh`を`flock`下で再生成、設計書§9.2に`describe_manifest_kinds`の内容と最終回答の形式を反映）
- [ ] まとめてコミット（評価の土台／回答形式の修正／ステップ2を分ける）。`git add`後は`git status`でステージ内容を確認する。コミットは`-s`（DCO）

## 既知のギャップ（実装前に分かっているもの）

