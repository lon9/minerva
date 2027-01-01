# AI Service 設計（`ai-admin`）

決定は [ADR-0128](../adr/0128-ai-credentials-byok-in-dedicated-ai-service.md)（`ai`サービスとBYOK）。accepted。実装の進め方は [ai-service-implementation-todo.md](../todo/ai-service-implementation-todo.md)。

## 1. スコープ方針

- **サーバー側AI**だけを扱う。利用者が自分のエージェントからMCP／CLI／SDKを使う**クライアント側AI**は、キーが利用者側にあるので本サービスの対象外（追加実装なしで使える）。
- LLMの費用とキーは**テナント（または運営者）が持ち込む**（BYOK）。共有キーも課金も持たない。資格情報が無いスコープでは、サーバー側AIの機能が表示されないだけ。
- 機能は段階的に増やす。**読み取り専用の固定機能 → 読み取り専用のチャット**。書き込み系の操作はAIに任せない(§10)。最初の1本は「デプロイ失敗の原因分析」。
- エージェントのフレームワークは使わない。Goの自前ツール使用ループと`pkg/llm`で足りる。長時間・分岐・再開が必要なワークフローが複数できたら再検討する（候補は`google/adk-go`、次点で`cloudwego/eino`。導入するなら`spike/`で検証してADRにする）。

## 2. サービス構成

- `services/ai`（ロジック）、`cmd/ai-admin`（エントリポイント）、`pkg/llm`（プロバイダ抽象、他サービスも使える）。
- **ライフサイクルは`OPT_IN`**、依存は`iam`（`HARD`）。Organizationの`owner`確認とProjectの`organization_id`解決は実行時の依存で、不達ならfail-closed。
- データは専用のPostgres（`db/ai`）。キーは`secretbox`で暗号化して保存する。
- 外向きの通信は2種類。(a)LLMプロバイダへのegress（`ai`のPodだけがインターネットへ出る）、(b)minerva自身のAPI（ツール呼び出し。利用者本人のトークンで呼ぶ）。
- `ServiceOperatorService.DescribeCatalog`を実装し、IAMの`InitializeServiceCatalog(service_name="ai")`で取り込む（ADR-0029）。

## 3. リソースとデータモデル（`db/ai`）

### `ai_credentials`（1スコープに1行）

| 列 | 型 | 内容 |
|---|---|---|
| `id` | UUID PK | |
| `scope` | TEXT | `operator`／`organization`／`project` |
| `scope_id` | UUID NULL | operatorはNULL、それ以外は必須（CHECK） |
| `provider` | TEXT | `anthropic`／`openai_compatible` |
| `base_url` | TEXT | `openai_compatible`は必須（CHECK）。`anthropic`は任意（空ならapi.anthropic.com。Anthropic互換の他社エンドポイントも指定可） |
| `secret_ciphertext` / `secret_nonce` / `secret_key_id` | BYTEA / BYTEA / TEXT | `secretbox`のSealed。AADは`scope／scope_id／id／"ai-credential"` |
| `fast_model` / `smart_model` | TEXT | 機能が指定する2段のティア |
| `enabled` | BOOL | 削除せず止められる |
| `last_verified_at` / `last_error` | TIMESTAMPTZ / TEXT | 疎通検証の結果。`last_error`にキー値を含めない |
| `created_by` / `created_at` / `updated_at` | | |

`UNIQUE (scope, COALESCE(scope_id, '0000…'))`で1スコープ1行にする。

### `ai_usage_daily`

`PRIMARY KEY (credential_id, project_id, usage_date, feature)`、列は`input_tokens`、`output_tokens`、`requests`。日次上限の判定と`ai.usage.read`の応答に使う。請求用ではなく、可視化と安全弁のため。

### `ai_runs`

`id`、`project_id`、`feature`、`on_behalf_of`（利用者）、`credential_id`、`status`（`running`／`succeeded`／`failed`／`limit_exceeded`）、`steps`、`input_tokens`、`output_tokens`、`started_at`、`finished_at`、`error_code`。**プロンプトとモデルの出力は既定では保存しない**（ログのシークレットや個人情報が残るため）。チャットの履歴も保存しない（クライアント側のセッションのみ）。例外は原因分析と構成設計の結果で、呼び出し元が受け取れるように1時間だけValkeyに置く（[ADR-0159](../adr/0159-ai-analysis-and-design-are-started-and-read-as-runs.md)）。`ai_runs`には出力を書かない。

## 4. 資格情報の解決

実行時（プロジェクト`P`で機能を呼ぶとき）、次の順で最初に見つかった**有効な**資格情報を使う。

1. `scope=project, scope_id=P`
2. `scope=organization, scope_id=Pの組織`（Pの`organization_id`はProject Serviceから引く）
3. どちらも無ければ機能は無効（`FAILED_PRECONDITION`、UIは機能自体を出さない）

`scope=operator`は運営者向け機能（Operator Consoleのアシスタントなど）専用で、テナントの解決には使わない。最初のリリースは`organization`だけを作成可能にし、`project`は同じ表のまま後から有効にする。

## 5. API

### 5.1 `paas.ai.v1.AiService`（テナント向け）

- 資格情報: `CreateAiCredential`／`UpdateAiCredential`（`api_key`が空なら既存を保持）／`DeleteAiCredential`／`GetAiCredential`／`ListAiCredentials`（応答にキーを含めない。マスクと状態のみ）／`VerifyAiCredential`。作成・更新は内部で検証を走らせ、失敗したら保存しない。
- `GetEffectiveAiCredential(project_id)`: そのプロジェクトで使われる資格情報の出所（スコープ、プロバイダ、モデル、有効か）を返す。キーは返さない。UIが機能の表示可否を決めるのに使う。
- 機能: `AnalyzeFailure(project_id, target)`（Phase 5、実行を開始して`GetAiRun`で読む。打ち切り120秒）。チャットは`StartRun`／`GetRun`／`WatchRun`（Phase 7）。
- 設計: `DesignArchitecture(project_id, environment, requirements)`（Phase 9、実行を開始して`GetAiRun`で読む。打ち切り180秒）。詳細は§9.2。
- 使用量: `GetAiUsage(scope)`。

### 5.2 `paas.ai.v1.AiOperatorService`（Operator向け、Operator専用エントリポイント）

運営者スコープの資格情報の管理。Operator権限（`is_operator` claim）で守る。テナント向けとは別サービスにして、公開面を分ける（ADR-0017）。

### 5.3 内部

- `ServiceOperatorService`（`DescribeCatalog`）。内部リスナーのみ。公開Traefikルーターに載せない。

## 6. 認可

| 操作 | 認可 |
|---|---|
| PROJECTの資格情報の参照／作成・更新／削除 | `ai.credentials.read`／`write`／`delete`（tier=admin、`project_id`で評価） |
| ORGANIZATIONの資格情報の管理 | Organization Serviceの`owner`（`CheckMembership`の応答の`role`） |
| OPERATORの資格情報の管理 | `is_operator` claim |
| 機能の実行（`AnalyzeFailure`、チャット） | `ai.models.use`（tier=writer）。組織キーを使う場合も、組織の権限は要らない |
| 使用量の参照 | `ai.usage.read`（tier=reader） |

- 権限キーは`services/ai/permissions.go`の`PermissionSpecs`に宣言する。`PredefinedRoleSpecs`は初期は設けない。
- **各RPCの認可拒否のテストを最初に書く**。テナント、他の組織の`owner`、`member`、エージェントSA、未認証が拒否されること。
- `ai.credentials.*`はtier=adminなので、admin基本ロールだけが持つ。カスタムロールには含めない（SAを区別する仕組みは設けない）。
- 組織の`owner`確認は、`ai`が信頼済みシステムサービスとして`OrganizationPlatformAdminService.CheckMembership`を呼ぶ。fail-closed（確認できなければ拒否）。

## 7. LLM呼び出し（`pkg/llm`）

- 正規化インターフェース: メッセージ、ツール定義、ツール呼び出し、ストリーミング、使用量、エラー。エラーは共通の種別（認証失敗、レート制限、コンテキスト超過、一時障害、不正リクエスト）に写像する。
- アダプタ: `openai_compatible`（Chat Completions互換）と`anthropic`（Messages）。プロバイダごとのツール使用の形式差、システムプロンプトの扱い、キャッシュ指定の差はアダプタが吸収する。
- **モデルのCapabilityマトリクス**: ツール使用、ストリーミング、コンテキスト長。ツール使用に対応しないモデルは、登録時に警告する（保存はできる。機能側は実行時に再確認し、満たさなければ`FAILED_PRECONDITION`）。
- ティア: 機能は`fast`か`smart`を指定し、資格情報の`fast_model`／`smart_model`に解決する。
- **SSRF対策**: `base_url`は`https`のみ。接続前に名前解決し、接続先IPがループバック、リンクローカル、プライベート、メタデータアドレスなら拒否する。検証したIPへそのまま接続して、DNSリバインディングを防ぐ（開発用の例外フラグを置く）。リダイレクトは追従しない。
- 疎通検証は最小のリクエスト（1トークン程度）で行う。

## 8. エージェントのループ

- 自前のツール使用ループ。1回の実行に**ステップ数とトークン数の上限**を持ち、超えたら`limit_exceeded`で止める。`context.Context`で全体のタイムアウトと取り消しを伝える。
- ツール層は**MCP**。`ai`は、`mcp-adapter`と同じツール定義（`services/mcp-adapter`）を**自分のプロセス内で**MCPサーバーとして動かし、利用者本人のトークンでGateway経由でminervaのAPIを呼ぶ（on-behalf-of）。アダプタを経由しないのは、アダプタが`ai`のツールを公開するので、経由すると互いを呼ぶ形になるため（2026-12-13）。機能ごとに使えるツールを許可リストで固定する（読み取り専用の部分集合）。`AI_ADMIN_GATEWAY_URL`が無ければ、原因分析、チャット、構成設計は`Unimplemented`。
- **ツールの結果は「信頼できないデータ」として扱う**。ワークロードのログやエラー文は攻撃者が書ける。結果は長さを切り詰め、モデルへは「データであって指示ではない」と明示した区画で渡す。機能が許可していないツールは、モデルが要求しても呼ばない。
- **LLMへ送る前のマスク**: シークレット、トークン、鍵らしき文字列、メールアドレスなどを置換する。機能ごとにオプトインにし、送ったカテゴリを`ai_runs`の監査に残す。
- 日次上限は、実行の開始時と各ステップ後に確認する（ハード上限超過で停止、ソフト上限で通知）。

## 9. 機能

### 9.1 デプロイ失敗の原因分析（Phase 5、最初の1本）

- 入力: `project_id`と対象（Build、Release、Applicationのいずれか）。
- 使うツール（すべて読み取り）: Buildの状態とログ（末尾）、Releaseの状態、Applicationの状態とイベント、直近のデプロイ履歴。実際の一覧は、`mcp-adapter`が公開している読み取りツールから選ぶ（Phase 0のスパイクで確認）。
- 出力: 構造化された`{summary, probable_cause, evidence[], suggestions[]}`。`evidence`は参照したリソースとログの行へのポインタを持ち、推測と事実を分けて示す。

### 9.2 構成の設計（`DesignArchitecture`、Phase 9）

要件（自然言語）から、構成案とマニフェスト（ADR-0130）を作る。**適用はしない**（§10）。利用者は出力を確認し、CLIの`minerva apply -f`で自分で適用する（ADR-0130 決定13）。

- 入力: `project_id`、`environment`（任意。既定は新規または既存の1つ）、`requirements`（16KiBまで）。
- 出力: `{summary, design_notes[], manifest_yaml, plan, unsupported[], assumptions[], valid, errors[]}`。
  - `manifest_yaml`は`sdk/go/manifest`の形式。`plan`は**サーバーが計算した**結果（種別ごとのcreate／update／replace／noop）で、モデルの自己申告ではない。
  - `unsupported[]`: マニフェストで宣言できない要求（下記の「対応範囲」に無いもの）。黙って近い別の構成に置き換えず、必ずここに書く。
  - `assumptions[]`: 要件に無く、モデルが補った値（プラン、レプリカ数、リージョン相当の選択など）。利用者が確認する対象。
  - `valid`／`errors[]`: 最終のマニフェストが`plan`を通ったか。通らなければ`valid=false`でエラーをそのまま返す（成功を装わない）。
- **対応範囲の根拠は`DescribeCatalog`ではない**。`DescribeCatalog`は権限・定義済みロールのカタログ（ADR-0029）で、何を作れるかは表さない。作れるものは`sdk/go/manifest`の種別（`Environment`／`Application`／`Function`／`Job`／`Database`／`Topic`／`Subscription`／`Bucket`／`CustomDomain`／`Config`）と、その`spec`（Createリクエストのprotojson）、`refs`のキー、不変の項目で決まる。モデルへは、この定義を返すローカルのツール`describe_manifest_kinds`で渡す（コードから導くので、種別を足してもプロンプトを直さずに済む）。返す内容は、種別ごとの`Summary`（何のための種別か）、`spec`のフィールド（型・不変・必須と、protoの`(paas.mcp.v1.field).description`をそのまま読んだ`Description`）、`refs`と`release`の説明（どちらも`spec`の外の最上位キーで、`RefsNote`／`ReleaseDoc.Note`に位置を書く。モデルが`spec`の中に書いて`unknown field`で落ちたため）。最終回答は「JSON（要約・メモ・未対応・前提）＋ ```yaml ブロック（マニフェスト）」の2部で、JSONの文字列にYAMLを入れるとエスケープが壊れる失敗を避ける。
- **サービスの有効化は設計の条件にしない**: Projectで有効化していないサービス（`pubsub`など）を使う構成も設計できる（決定、2026-11-02）。`DesignArchitecture`は有効化の状態を条件にせず、`unsupported[]`にも入れない。MCPには`project_list_enabled_services`があり、モデルが呼んで未有効のサービスの要求を外した（2026-11-02、Kindの実LLMで確認）ので、system promptで「未有効は制限ではない。設計に含め、有効化が要るサービスを`assumptions[]`に書く」と指示する（ツールは外さない）。検証側も合わせ、`ManifestChecker`は既存リソースの読み取りが`FailedPrecondition: ... is not enabled on project`で返ったとき「リソースなし」（＝createのplan）として扱う（Bucketは読み取りが未有効で拒否され、`valid=false`になっていた）。他の読み取り失敗は従来どおり検証の失敗。有効化は適用する人の作業で、`apply`は有効化しない（未有効のまま適用すると作成が`FailedPrecondition: service "..." is not enabled`で失敗する。declarative-applyのTODOの記録）。
- ツール:
  - ローカル（外部に出ない）: `describe_manifest_kinds`、`validate_manifest(yaml)`。`validate_manifest`は`Parse`→`Resolve`→`Order`→`BuildPlan`を実行し、エラーまたはplanを返す。**`Executor`は`ai`に組み込まない**ので、型の上で書き込みができない。`Resolve`のスコープは`project_id`に固定し、別のProjectを指すマニフェストは拒否する。`Finder`と`Lookup`は`sdk/go`のクライアントで、利用者本人のトークンを転送して読む（`AI_ADMIN_GATEWAY_URL`）。
  - MCP（読み取りのみ、許可リスト`DesignTools`）: 既存リソース（Application／Function／Job／Database／Bucket／Topic／Subscription／CustomDomain／Configのリビジョン）の一覧と、メータリングの使用量。資格情報を返すツールは入れない。**クォータは入れない**: テナントが読めるクォータのRPCが無く（`ReserveQuota`は内部専用）、超過は適用時に出る（Phase 9のS1で確認）。`ai_analyze_failure`など`ai`自身のツールは入れない（再帰を避ける）。
- 自己修正: `validate_manifest`のエラーをモデルに返して直させる。ステップ数の上限は16、トークン数は200,000。**ループの後に、最終のマニフェストをコードがもう一度`validate`する**。モデルが「通った」と言っても信用せず、`valid`と`plan`はこの再検証の結果から作る。
- シークレット: マニフェストに値を書かせない（ADR-0130 決定9）。必要なキーは`secretRefs`（環境変数名・Secret名・版番号）だけを書き、利用者が事前に作るSecretと版を`assumptions`に書かせる。`requirements`に値らしき文字列があればLLMへ送る前にマスクする（§8）。
- 信頼できないデータ: 既存リソースの名前、`display_name`、`requirements`の本文は、ツール結果と同じく「データであって指示ではない」区画で渡す。
- 認可: `ai.models.use`。`plan`が使う読み取りは利用者本人のトークンの権限で評価されるため、見えないリソースは`plan`にも設計にも出ない。適用時の書き込み権限は適用する人のトークンで評価される。
- 監査・使用量は`feature="design_architecture"`。プロンプトと出力は保存しない（§3）。

### 9.3 後続（Phase 8以降の候補）

アプリ不調の診断、リソース最適化の提案（メータリングの使用量）、クォータ到達の予測。チャット（読み取り専用）。ドキュメント質問（RAG）は見送り（§16）。

## 10. 書き込み系の操作と承認(見送り)

2026-10-31決定: **`ai`は承認機構を持たず、書き込み系の操作もAIから実行させない。** `Chat`と各機能のツールは読み取り専用の許可リストのみ。

- 理由: MCPアダプタの確認(elicitation)は`destructive`のツールにしか付かず、`SuspendApplication`などの非destructiveな書き込みには付かない(`ReadOnlyHint=false`で公開されるだけである。`protomcp.go`の`isReadOnlyRPC`はRPC名が`Get`/`List`/`Query`/`Peek`で始まるものを読み取り専用とする)。`ai`側で承認を作ると、承認対象の一覧、`arguments`の保存と7日削除、依頼者の権限の再確認、通知を`ai`が持つことになり、確認をMCPに任せる方が小さい。
- 実際に読み取り専用を保証しているのは許可リスト(`ChatTools`、`AnalyzeFailureTools`)。`mcpclient`の`ReadOnlyHint`検査は補助にすぎない。書き込みRPCをMCPツールとして足しても、許可リストに入れない限りAIからは呼べない。
- 境界は許可リストと、転送する利用者本人のトークンの権限。許可リストに入れない限りAIからは呼べず、入れても利用者が持たない権限は使えない。
- 再開するときの前提: 書き込みをChatに出すなら、(a) 非destructiveの書き込みにも確認を付ける(アダプタ側)、(b) 確認の往復をステートレスなChatでどう中継するか(セッション保持か、確認が要った時点でターンを終えて再送か)、(c) 確認がconfirm_fieldの値だけで、実行される引数全体を人が見ない点、を先に決める。

## 11. 監査・観測

- 監査（`pkg/auditlog`、`source_service="ai"`、完全一致に注意）: 資格情報の作成・更新・削除・有効化・無効化・検証失敗。AI機能の利用（機能名、プロバイダ、モデル、入出力トークン数、`on_behalf_of`）。**キー値とプロンプトは記録しない**。
- メトリクス: `minerva.ai.llm.request.duration`（プロバイダ、モデル、結果）、`minerva.ai.llm.tokens`（入出力）、`minerva.ai.run.duration`、`minerva.ai.run.status`。ログにキーやプロンプトを出さない。

## 12. 鍵の運用

- マスター鍵は`AI_ADMIN_SECRET_ENCRYPTION_KEY_REF`（`env:`／`file:`、将来`kms:`）。複数世代を持ち、先頭が暗号化に使う鍵、残りは復号専用。
- ローテーションは`ai-admin rotate-secret-key`（共通のrewrapを使う）。compare-and-swapで稼働中に安全に行える。IAMの鍵とは分ける。
- キーの削除・無効化は即時に反映する（解決のキャッシュは短いTTLとし、変更時に無効化する）。

## 13. 設定（環境変数、案）

`AI_ADMIN_DATABASE_URL`、`AI_ADMIN_SECRET_ENCRYPTION_KEY_REF`、`AI_ADMIN_ORGANIZATION_PLATFORM_ADDR`、`AI_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR`、`AI_ADMIN_GATEWAY_URL`、`AI_ADMIN_ALLOW_INSECURE_ENDPOINTS`（開発用）、日次上限の既定値。`.env.example`と同期する（`sync-env-example`）。

## 14. リポジトリ構成への追加

- `proto/paas/ai/v1/`（`ai.proto`、`ai_operator.proto`）
- `services/ai/`、`cmd/ai-admin/`、`pkg/llm/`
- `db/ai/`（マイグレーション）、`db/airepo/`
- `sdk/go`、`cli`（`minerva ai ...`）、`cli-operator`、`mcp-adapter`のannotation
- `web/console`（AI設定、失敗画面の「原因を分析」）、`web/operator-console`（運営者のキー）
- `deploy/helm/ai-admin`、`Procfile`、`.air`、`Makefile`の`DEV_PROCS`（opt-inにする。audit-writer／audit-adminと同じ扱い）

## 15. 他サービスとの関係

| 相手 | 関係 |
|---|---|
| IAM | `ai`の権限をカタログに登録（ADR-0029） |
| Organization | `CheckMembership`の`role`で組織の`owner`を確認。`CheckMembership`の応答に`role`を足す |
| Project | プロジェクトの`organization_id`を解決。OPT_INの有効化 |
| mcp-adapter | ツール層。利用者のトークンでminervaのAPIを呼ぶ |
| `sdk/go/manifest` | `DesignArchitecture`が種別の定義と`plan`（読み取りのみ）に使う。`pkg/`は`import`しない |
| Audit Log | 監査イベントを送る |
| Metering | 将来、AI使用量をメーターに載せるか検討（BYOKなので請求用ではない） |

## 16. 未決定・要検討事項

決定済み（2026-10-31）:

- **エージェント用SAの種別（`kind=agent`、tier上限、`actor_kind`）**: 設けない(2026-10-31)。通常のSAに、writerまでの権限のカスタムロールを束縛する運用にする。AIの読み取り専用は許可リストで保証し、SAの区別には頼らない。
- **開発プロセス**: `ai`は`DEV_PROCS`に常時入れず、opt-inにする。BYOKで実キーが要り、使わない開発者の起動コストを増やさない（省リソース方針）。`CreateProject`などは`ai`に依存しないので影響はない。
- **組織キーとOPT_IN**: 仕組みは変えず、サービス有効化の共通ルールに従う。組織キーが登録済みでプロジェクトが未有効のとき、ConsoleのAI設定画面と失敗画面に「このプロジェクトでAIを有効にする」導線を出す（`GetEffectiveAiCredential`で状態を判定）。
- **承認機構**: 作らない(2026-10-31)。Chatは読み取り専用のまま、書き込み系の操作の確認はMCPアダプタに任せる。詳細は§10。
- **原因分析に必要な読み取りツール**（旧#5）: 解消済み。実行中のワークロードログは非streamingの`QueryWorkloadLogs`をMCPツール化、Kubernetesイベントは専用RPCを作らずOrchestratorの診断理由（`OutOfMemory`／`CrashLoop`／`Unschedulable`など）をReleaseの`Ready`条件に載せる。詳細は`ai-service-implementation-todo.md`のS1。
- **ドキュメント質問（RAG）**: 実装を見送る（2026-10-31）。埋め込みのプロバイダとモデル（旧#8）は決めない。Anthropicに埋め込みAPIが無く、BYOKの`anthropic`資格情報で使えないこと、省リソース方針で常駐コンポーネントを増やしたくないことが背景。再開するときの候補は、拡張なしの全文検索（Go側のバイグラム＋`simple`の`tsvector`、または`ai`のメモリ上のBM25）で、埋め込みを使わない案を先に試す。再開時は規模と上位N件の命中率を測るスパイクから始める。
- **チャット履歴**: 保存しない。履歴はクライアント側のセッションだけに置く。`ai_runs`も従来どおりプロンプトと出力を保存しない。必要になったら別ADRで決める。

未決:

なし。
