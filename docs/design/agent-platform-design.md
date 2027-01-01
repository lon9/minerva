# エージェント向けプラットフォーム 設計

決定は [ADR-0155](../adr/0155-agents-are-primary-users-of-tenant-services.md)（accepted）。使われ方の具体例は [agent-platform-use-cases.md](agent-platform-use-cases.md)。現状の採点と実装順は [agent-platform-implementation-todo.md](../todo/agent-platform-implementation-todo.md)。

この文書は全体像と共通の土台を扱う。個々の仕組みの詳細は、それぞれのADRと設計書で決める。

## 1. 目指す使われ方

利用者がエージェントにタスクを任せ、エージェントがminervaのサービスを使って進める。

1. 人が「このリポジトリのバグを直して」と依頼する
2. エージェントが作業場所を用意し、コードを直してテストを実行する
3. アプリを立てて動作を確認し、ログと結果を保存する
4. 利用者が確認できるURLを公開する
5. 人が確認して本番に反映し、検証用のリソースは期限で片付けられる（本番へ反映する権限は、エージェントのIAMのロールに付けない。6章、ADR-0175）

これは一例で、対象はテナント向けサービス全体である。エージェントの頭脳（ループ、計画、モデル、LLMのキー）は利用者が持ち込む。

エージェントの動く場所は2つある。

- **外から使う。** 利用者の手元などで動くエージェントが、MCP・CLI・SDKでminervaを操作する。最初の対象はこれである。
- **中で動かす。** エージェント自体を作業場所の中で動かす。ADR-0155の順序の最後（自律実行）で検討する。中で動くエージェントも、外から使う場合と同じ道具と統制を使う。

## 2. 用語

| 用語 | 意味 |
|---|---|
| 作業単位（Task） | 1つの依頼。目的、状態、実行の記録、成果物、上限を持ち、別のエージェントや人が引き継げる。作ったリソースの所有者でもある。Project ServiceのAPIのリソース（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)、実装済み。8章） |
| 作業場所（Workspace） | 作業単位ごとの隔離環境。コマンド実行とファイルの出し入れを行う（5章） |

## 3. 全体の構成

| 層 | 役割 | 現状 |
|---|---|---|
| エージェント（利用者側） | 判断と実行順 | 対象外 |
| 接続（MCPアダプタ、CLI、SDK） | 道具を見つけて呼ぶ | あり。待つツールとサーバーの説明は追加済み。探し方はクライアントに任せる（4.3） |
| 統制 | 権限、上限、記録、後片付け、停止 | あり（IAMのロール、頻度の上限、Taskの期限、エージェント単位の停止）。費用の上限は無い。承認の仕組みは取り下げた（4.6） |
| 作業場所 | コマンド実行とファイル操作 | `workspace`サービス（実装済み、Kindで確認。5章） |
| 既存サービス | 実行、保存、公開 | あり |

## 4. 共通の土台

### 4.1 権限の範囲（実装済み、2026-12-13）

MCPクライアントには専用audience `minerva-mcp`のトークンを渡し、利用者が同意画面で読み取りだけか変更を含むかを選ぶ。トークンで呼べるのはMCPツールのRPCだけで、下流（ForwardAuthと内部リスナーの再検証）が強制する（[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の2026-12-13の更新）。順序はPhase 0の結果で見直し、待つツール（4.4）を先にした。

ADR-0155のRisksのとおり、安全の境界はこのトークンの権限と上限に置く。ツールの注釈や確認（4.6）は境界にしない。

### 4.2 エージェントの識別（実装済み、2026-12-16）

監査ログはトークンの`client_id`を記録する。エージェントは、minervaの登録窓口`POST /iam/register`で自分のOAuthクライアントを登録し、エージェントごとに`client_id`を持つ（[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)）。Hydraの動的クライアント登録（RFC 7591）は既定で無効で、有効にすると認証なしで任意のscopeとaudienceを登録できてしまう（2026-12-15に、当初の「Hydraが非対応」という判断が誤りと分かった）ため、minervaが窓口を持ち、制約を強制する。

- 登録できるのは公開クライアントで、audienceは`minerva-mcp`だけ。範囲外は`invalid_client_metadata`か`invalid_redirect_uri`で拒否する。窓口はTraefikで頻度（IPごとに1分10回）と本文16KiBを制限する
- 同意画面には「未確認」と出す。利用者あたり20個まで。登録の掃除役がある
- 利用者は、自分のクライアントの一覧と削除をRPC・CLI・SDK・Consoleで行える
- **削除が停止になる。** MCPクライアントを削除すると、Gatewayが約5秒でそのエージェントを拒否し、作ったTaskを閉じる。停止が読めないときは拒否する（[ADR-0169](../adr/0169-removing-an-mcp-client-stops-the-agent.md)）。単位は利用者とMCPクライアントの組である
- `client_id`を名前に引けるのは、クライアントが残っている間の利用者本人の一覧だけ
- `kind=agent`（ADR-0129、取り下げ）は復活させず、クライアント単位で区別する

人のいない実行の認証は、ServiceAccountの`client_credentials`にする（[ADR-0166](../adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)）。MCPはSAのトークンを受け付け、権限はIAMのロールだけで決める。ブラウザの無い環境の人は、Hydra標準のデバイス認可（RFC 8628）でログインする。

### 4.3 ツールの探し方

テナント向けリスナーの`tools/list`は、確認（elicitation）に対応するクライアントで186ツール・約186KB、非対応で153ツール・約165KBである（2026-12-13、待つツールを足す前。`cmd/mcp-adapter`と同じprotoを読み込み、インメモリ接続で全ツールのJSONの長さを合計して実測）。`claude-sonnet-5-5`で約6.9万トークンあり（2026-12-13、一覧の有無で最初の要求のトークン数を比較）、作業を始める前に文脈を消費する。案は次のとおりで、組み合わせてもよい。比較と決定は下のとおりである。

| 案 | 内容 | 懸念 |
|---|---|---|
| 有効なサービスだけ出す | Projectで有効なサービスのツールに絞る | 全部有効なProjectでは減らない |
| 目的別の少数の入口 | 検索ツールで必要なツールを探して呼ぶ | 型付きの引数と注釈の扱いが難しい |
| 接続先をサービス群で分ける | クライアントが必要な分だけ接続する | 利用者の設定が増える |

同じ日に、アダプタの前に中継を置いて3案を再現し、比べた（[TODO](../todo/agent-platform-implementation-todo.md)の「ツールの探し方の比較」）。最初の要求は、全件73,992、有効なサービスだけ66,798、接続先を分ける44,387、検索の入口4,733トークンだった。参考に、クライアント側のツール検索を使うと8,139トークンで、サーバーの変更は要らないが、その機能を持つクライアントに限る。どの案もシナリオの手順1〜3を完了した。サーバーは変えず、クライアントのツール検索に任せる（[ADR-0160](../adr/0160-mcp-tool-discovery-is-left-to-the-client.md)、2026-12-13）。

数字に出ない制約は次のとおり。

- 有効なサービスだけ: `tools/list`は接続時で、Projectがまだ分からない。ProjectをURLかヘッダで指定する設定が要る（`tools/list_changed`はクライアントの対応が揃わない）
- 検索の入口: 1つの呼び出し用ツールになると、ツールごとの`readOnlyHint`と`destructiveHint`、ツール名ごとのクライアントの許可設定が効かなくなる。サーバーの確認（4.6）とトークンの権限は変わらない
- 接続先を分ける: 利用者が接続先を選んで設定する。ログインと同意が接続先ごとに要る可能性がある（未確認）

サーバーの説明（`Instructions`）は2026-12-13に追加した。どの目的にどのサービスを使うか、待ち方、削除の確認が取り消されたときの扱いを書く（テナント向けのみ、約1.4千文字）。

### 4.4 待ち方

ストリーミングRPCはMCPで公開していない（1回の呼び出しで1応答。[ADR-0138](../adr/0138-build-logs-stream-live-from-the-build-pod.md)）。そのため、状態の共通形（[ADR-0136](../adr/0136-resources-report-one-common-status-and-a-single-terminal-state-rule.md)）を使う待つツール`wait_for_resource`を1つ用意した（`services/mcp-adapter/protomcp/wait.go`、[mcp-adapter-design.md](mcp-adapter-design.md) 6.5）。待っても進まない状態（昇格待ちのRelease、最初のワークロードを待つ作成直後のEnvironment、起動に失敗するコンテナ、拒否された削除、運用者待ちの削除）は、時間切れを待たず`BLOCKED`を返す。

- 対象は、応答の`status`に共通の`phase`と`reason`がある`Get`のツール。protoから判定するので、サービスごとのコードは無い
- 1回の呼び出しは最大50秒。MCPの一部のSDKは要求の時間切れが既定で60秒のためである。時間切れではその時点の状態を返し、エージェントは同じ呼び出しを繰り返す
- 読み取りの一時的な失敗（`Unavailable`、`DeadlineExceeded`）では待ちを打ち切らない（2026-12-16、[mcp-adapter-design.md](mcp-adapter-design.md) 6.5）
- 待てないもの: 同期で書くので待つ対象が無いリソース（Config、Secret）と、`Get`が無いもの（Jobの実行）。KVは共通の`phase`と`reason`を持つので待てる

### 4.5 片付け

`labels`を持つリソースでも、受け付けるのは`paas.dev/managed-by`だけである（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)）。Build、Release、Configは`labels`自体を持たない。`minerva apply --prune`は、この目印を使って自分が管理するリソースだけを削除する。作業単位の後片付けは、Task（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)）が持つ。

削除などの破壊的なツール33個は、確認に非対応のクライアントには出ない。無人実行の`claude -p`は確認に対応すると申告して自動で取り消すため、ツールは出るが常に失敗する（2026-12-13実測）。人のいない実行では、作ったものを消せない。片付けをクライアントの対応に頼らないよう、期限による削除はminerva側で行う。確認を省く権限は足さない（2026-12-13決定）。

**1段階目（実装済み、2026-12-13）。** `create_task`でTaskを作り、その`task_id`を指定して作ったEnvironmentは、期限（既定24時間、最長7日）か`close_task`で、中のDatabaseとKVを含めて削除される。エージェントは削除系ツールを呼ばずに片付けられる。削除保護のあるDatabaseがあるEnvironmentは残り、Taskが理由を示す（`DeletionBlocked`。待機は打ち切る）。既存のEnvironmentに直接作ったリソースは片付かない。

**期限前の通知（実装済み、2026-12-17）。** 期限の1時間前に、Taskの作成者だけへ`task.expiring`を送る（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)）。

**2段階目（実装済み、2026-12-14）。** Bucket、Secret、Topic、Subscription、CustomDomainは、作成の要求に`task_id`を指定すると、そのTaskが閉じる時に削除される。指定には削除の権限も要る。Taskが所有しないSubscriptionが付いたTopicは残り、Taskが理由を示す。ServiceAccount、RoleBinding、WorkloadIdentityBinding、Registryのリポジトリは対象外。詳細は[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)の2026-12-14の追記。

### 4.6 承認

破壊的操作の確認は、クライアント側が応答する。自律エージェントでは自分で応答できるため、人の承認の保証にはならない。人の承認が要る操作は、IAMのAccessRequestのように、状態をminerva側に持つ。今はこの仕組みが無い（2026-12-19に[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)で承認依頼を取り下げた。エージェントの権限は、人がIAMのロールで絞る）。

### 4.7 送り直し（`request_id`、実装済み、2026-12-13）

応答を失ったエージェントが同じ要求を送り直しても二度実行されないように、次の作成系は任意の`request_id`（128文字まで）を受け取る。サーバーは対応表を持たず、`request_id`から作る対象の識別子を決める（`pkg/requestid`）。同じ`request_id`の送り直しは、最初の呼び出しの結果を返し、他の項目は比べない。

| RPC | 同じとみなす範囲 | 覚えている期間 |
|---|---|---|
| `CreateApplication` | Environment、`name` | Applicationがある間 |
| `RunJob` | Job | 実行が一覧に残る間（終了後7日） |
| `TriggerBuild` | Environment、`application_id`、`destination_repository` | Buildがある間（参照が無くなってから7日で消える。ADR-0083） |
| `DeployFunction` | Environment、Function | 同上 |
| `PublishMessage` | Topic | 2分（JetStreamの`Nats-Msg-Id`の重複排除の窓） |

期間を過ぎた送り直しは、もう一度実行される。このとき作られるBuildや実行は、消えた前のものと同じ識別子になるので、ログと監査の記録では1つの識別子に両方が残る。`PublishMessage`の`Nats-Msg-Id`（`request_id`のハッシュ）はメッセージのヘッダーに残り、購読側にも見える。MCPでは、エージェントがツールの説明を読んで`request_id`を自分で付ける。CLIは`--request-id`、SDKは要求の項目（GoのRunJobとPublishMessageはオプション）で指定する。SDKとCLIは自動では付けない。

他の作成系（`CreateRelease`、版の作成、`CreateTask`など）は`request_id`を持たず、送り直すと二度実行される（TODOの「`request_id`の洗い出し」）。

### 4.8 安全な変更（実装済み、2026-12-14）

- **同時の変更。** テナント向けの`update_mask`を持つ`Update*`は、etagが必須である（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md) 決定8）。無ければ`INVALID_ARGUMENT`、古ければ`ABORTED`で、どちらの文も「読み直して再試行」を示す。`UpdateDestination`と`UpdateAiCredential`は要求のメッセージが運用者向けと共通なので、運用者向けの通知の宛先とAIの資格情報の更新も必須になる。
- **etagを持たない操作**は、オンとオフや停止のように望む状態を指定するもの（`SetAutoActivate`、`SetEnvironmentSuspended`、`SetAiCredentialEnabled`など）である。読んだ値から要求を組み立てないので、最後の指定が勝つ。
- **実行前の確認**（`validate_only`）は足さない（2026-12-14決定）。proto、全サービス、3言語のSDKに広がり、Phase 0の実行でこれが無くて詰まった例は記録されていない。必要になれば、影響の大きい操作から検討する。

### 4.9 呼び出しの頻度の上限（実装済み、2026-12-14）

MCPクライアントのトークンの要求は、ForwardAuthが利用者と`client_id`の組ごとに数え、1分300回か1時間3,000回、または利用者の全クライアント合算で1分900回か1時間9,000回を超えると429で拒否する（[ADR-0162](../adr/0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)）。CLIとConsoleは数えない。拒否の文面は待つ秒数を示す。回数はValkeyに置き、Valkeyが応答しない間は通す。

安全の境界ではない。CLIの認証情報を読めるエージェントは回避できる。エージェントごとにクライアントを登録するので（4.2）、利用者とクライアントの組の上限がエージェント単位の上限になる。費用の上限は無い（10章）。

## 5. 作業場所（Workspace）

形は[ADR-0161](../adr/0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)と[workspace-design.md](workspace-design.md)で決め、2026-12-13に実装した（Kindで確認）。実行はKubernetesのexec、通信は既定で全て止めて選んだ場合だけインターネットを許可し、新しい`workspace`サービスに置き、ファイルは残さない。orchestratorがPodを作る（8.2）。

検証のためにコマンドを実行し、ファイルを出し入れする隔離環境。

- **実行。** `ExecCommand`は45秒までの短いコマンド用。それを超えるコマンドは`StartExec`／`GetExec`で非同期に実行する（最大2時間、出力はオフセット指定で読む。2026-12-18）
- **プラン。** `small`（0.5 CPU、512Mi）、`medium`（1 CPU、1Gi）、`large`（4 CPU、8Gi、ディスク20Gi。[ADR-0173](../adr/0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md)）。Projectあたりの数の既定は10個で、設定で変えられる
- **イメージ。** 固定の一覧に加えて、ProjectのRegistryのイメージから起動できる（2026-12-18、Kindで確認）。開発用のイメージ（Go、Node）の作り方は、このリポジトリの`deploy/images/workspace-dev*`にある。言語に依る事情はプラットフォームに入れず、利用者側が持つ

**何が開くか。** エージェントが、Projectの中で任意のコードを実行できる。

**安全の土台（外さない）。**

- テナントのPodと同じgVisor必須（[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）、非root、`capabilities.drop: [ALL]`
- ServiceAccountトークンと資格情報を渡さない。Gitの資格情報とLLMのキーも置かない（7章）
- 通信は既定で全て拒否し、選んだ作業場所だけインターネットへの外向きを許可する。許可には別の権限（`internetUser`）が要る。APIサーバーとメタデータへは届かない。宛先を絞る方法は[ADR-0174](../adr/0174-workspace-reaches-only-named-application-ports-in-its-environment.md)（proposed）で提案している
- 期限とクォータを持つ
- 専用の権限キーを設け、writerに自動では含めない

**採用しなかった代替。** 対話的な実行を持たず、1回ずつの実行（Job）を使い、待ちと出力の取得だけを足す案。外向き通信を止める指定がJobに無く、コマンドごとにJobの作成が要るため、作業場所を別のサービスにした。

**スパイクの結果（2026-12-13、Kind）。** gVisorのPodで、Kubernetesのexecによる実行とファイル転送（100MB）は動く。port-forwardは使えない。クライアントを中断しても中のコマンドは動き続けるので、時間切れと中止は作業場所の中で実現する。起動はウォームプールなしで約1秒（イメージ取得済み）、何もしていないPodのメモリは約24MB（runcは約3MB）。詳細は[agent-workspace-spike-results.md](../spikes/agent-workspace-spike-results.md)。

**コードの渡し方。** 3つある。gitの参照、インライン（16ファイル・合計64KiBまで、Functionのデプロイだけ。[ADR-0114](../adr/0114-function-inline-source-in-build-crd-edited-from-web-console.md)）、署名付きURLへのアップロード（`create_source_upload`が返すURLに`.tar.gz`を送り、`tarball_object_ref`で指定する。圧縮後64MiBまで。2026-12-14、[ADR-0164](../adr/0164-local-source-is-uploaded-through-a-presigned-url-to-a-build-system-bucket.md)）。アップロードにはシェルとHTTPが要るので、MCPだけのクライアントはインラインを使う。

作業場所の中へ送るファイルは1回4MiBまでで、Storageを経由する経路は無い（StorageにURL署名のRPCが無く、作業場所はStorageの許可ポリシーから除外されている）。リポジトリのソースは、`scripts/workspace-dev/ws.sh`が`git ls-files`のtarballを3.5MB刻みで書き、ハッシュで照合して送る。

大きなリポジトリでは、この送り方は重い。軽くする案は次のとおりで、いずれも案の段階である（2026-12-19、TODOの5a）。

| 案 | 内容 | 状態 |
|---|---|---|
| ベースをイメージに焼く | ベースのコミット`B`（`.git`を含む）と依存を入れたイメージをRegistryに置く。開始時に`git bundle B..H`の差分だけを送る。イメージはコミットのSHAをタグにし、定期的か`main`へのマージごとに作り直す | 部品はある。所要時間は未計測 |
| 外でcloneして送る | プライベートなリポジトリは、手元かApplicationが自分の資格情報でcloneして送る。作業場所に資格情報を置かない | 今できる |
| Volumeで共有する | ApplicationのPVCに元リポジトリを置き、タスクごとに`git clone --shared`した作業ディレクトリだけを作業場所にマウントする | [ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)（accepted。この共有は段階2）。gVisorでのスパイクが先 |
| 作業場所でcloneする | `INTERNET`を許可して`git clone`する。公開リポジトリだけで、宛先は絞れない（ADR-0174は未承認） | できる想定。Kindでの記録は無い |

`git worktree`は、作業場所をまたぐ共有には使えない（`.git`の絶対パス参照のため）。作業場所の使い回しは、Taskをまたいではしない（隔離と後片付けの保証が崩れるため）。同じTaskの中での再利用は、今もできる。

### 5.1 並列開発（Phase 5、2026-12-18決定）

複数のエージェントが、課題ごとにTaskと作業場所を持って並列に開発する（最初の題材はminerva自体。[ユースケース9](agent-platform-use-cases.md)）。

- **エージェントは作業場所の外で動かす。** 手元のClaude Codeなどが操作する。LLMの認証と費用は利用者が持つ。作業場所は検証だけに使い、LLMを呼ばない
- **プラットフォームは言語に依らない仕組みだけを持つ。** 非同期exec、`large`プラン、Registryのイメージ。言語ごとの道具（開発用イメージ、`ws.sh`、手順書）は利用者側（このリポジトリ）が持つ
- **結果は差分で返す。** `ws.sh pull`が作業場所の差分を手元に適用する（4MiBまで）。pushとPRの作成は、作業場所に資格情報を置かず、手元から利用者自身の資格情報で行う（推奨案、未承認。10章）
- **回せない検証。** `db/...`、`e2e/...`、Kindの確認は、作業場所の中でDockerが動かないため回せない。MinervaのAPIを呼ぶテストも、作業場所が入り口へ届かないため回せない
- **確認（2026-12-19、Kind）。** `medium`の作業場所3つで、領域の違う課題の`go vet`と`go test`を同時に回し、3つの差分が衝突なく手元に適用された。同じファイルを直す担当同士の統合は未確認

## 6. 公開

利用者が確認するためのアプリ公開は、既定を認証ありにする。Applicationの`access_auth`は既に`IAM`が既定である（[ADR-0122](../adr/0122-application-access-auth-iam-or-public-via-forwardauth.md)）。ブラウザでは、利用者がCLIのローカル中継`minerva applications proxy`で開く（[ADR-0163](../adr/0163-signed-in-applications-are-opened-in-a-browser-through-a-local-cli-proxy.md)。ブラウザ向けのログインは足していない。2026-12-14）。

インターネットへの認証なし（`PUBLIC`）の公開は、誰でも内容を見られるようになる。エージェントに許すかどうかは、人がIAMのロールで決める（[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）。サービスはMCP経由かどうかで挙動を変えない。エージェント用のロールに、公開を変える権限を付けなければ、普通の403になる。

## 7. 秘密の扱い

`AddSecretVersion`と`AccessSecretVersion`は、意図してMCPに公開していない（`proto/paas/secret/v1/secret.proto`）。エージェントはMCPからSecretの値を読み書きできず、値は人が入れる。この形を保つ。Configの`secret_refs`で名前を参照することは、2026-12-13からMCPでもできる（[ADR-0156](../adr/0156-config-reads-secret-values-on-the-users-behalf-over-an-internal-rpc.md)。値は`config`にだけ返る。デプロイできるエージェントは、アプリに値をログへ出させて間接的に読める）。作業場所にSecretやLLMのキーを置くと、そこで動くコードから読めるため、置く場合は別のADRで決める。LLMのキーは置かないと決めた（[ADR-0168](../adr/0168-llm-keys-are-not-placed-in-workspaces-and-the-relay-is-deferred.md)）。Gitの書き込み資格情報も、外向き通信を許可した作業場所から外へ送られうるため、置かない方針を推奨する（未承認）。その場合、プライベートなリポジトリは、作業場所の外（手元かApplication）でcloneして送るか、Buildで開発用イメージに焼く（5章）。

### 7.1 作業の記録と保存期間（2026-12-14決定）

エージェントが書いた内容は、次の場所に残る。秘密の混入は、ツールの説明で防ぐ（秘密を引数や説明に書かず、ファイルで渡す）。記録の前に伏せ字にする処理は足さない。形の決まらないパスワードを見分けられないためである。

| 記録 | 残る内容 | 保存期間 |
|---|---|---|
| Task | 説明（1KiBまで）、作成者、`client_id` | 閉じて90日。中身は監査に送らない（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)の2026-12-14の追記） |
| 監査 | 操作と主体。作業場所のコマンド行（4KiBまで、出力は残さない） | Projectの`retention_class`（30／90／365日、既定90日） |
| ワークロードのログ | アプリが出力した内容 | 7日（[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)） |
| AIの分析と設計の結果 | 依頼と結果 | 1時間（[ADR-0159](../adr/0159-ai-analysis-and-design-are-started-and-read-as-runs.md)） |

ツールの応答の内容は、エージェントを通じてLLMの事業者にも渡る。minervaは、その先の保存期間を管理できない。

## 8. 必要になるサービス

省リソースの方針（ADR-0155のRisks）から、常駐するものは増やさない前提で、新しく要りそうなのは次の2つである。後の段階で3つ目が要る可能性がある。

| 候補 | 理由 | 推奨 |
|---|---|---|
| 作業単位（Task） | 期限での削除（4.5）、引き継ぎ、親子関係（8.1）の状態を持つ場所が要る。所有の目印だけでは、期限を表せず、`labels`を持たないリソース（Build、Release、Config）も扱えない | Project ServiceのAPIのリソースにした（ADR-0157、実装済み）。承認の仕組みは取り下げた（4.6） |
| 作業場所（Workspace） | 続けての実行、ファイルの出し入れ、期限での削除（5章）。Applicationサービスの「あるべき状態に合わせ続ける」作りとは、負荷の形と権限が違う | 新しい`workspace`サービスにした（2026-12-13決定・実装、ADR-0161） |
| 外向き通信の中継（後の段階） | 作業場所から許可した宛先だけに通す。LLMのキーを作業場所に置かず、中継が付け加えれば、中のコードからキーを読まれない（7章） | CiliumのFQDN指定は、`serverNames`を足してもTLSの中の`Host`を確かめないため、同じCDNの別のホストに届く（2026-12-13確認。CiliumのTLS終端は未確認）。これを受け入れられない場合と、キーを付け加える場合は中継が要る |

次は、既存のサービスを広げて対応する。

| 必要なこと | 広げる先 |
|---|---|
| ツールの探し方、サーバーの説明、待つツール（4.3、4.4） | MCPアダプタ |
| エージェントの識別（4.2） | IAM。登録窓口をiam-adminに置き、Hydra管理APIでクライアントを作る（ADR-0165、実装済み） |
| 専用audienceとscope（4.1、実装済み） | IAMとMCPアダプタ |
| ファイルの保存、手元のコードの受け渡し（5章） | Storage（256KiBまでのオブジェクトRPC、[ADR-0167](../adr/0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)、2026-12-17実装）、Build（`tarball`ソースの対応） |
| Applicationの永続領域、ApplicationとWorkspaceのファイル共有 | 新しいサービスは作らない。Volume（PVC）をEnvironmentのリソースとしてApplication Serviceに`VolumeService`として足す（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)、accepted） |
| エージェント単位の上限と費用 | Projectのクォータ、Metering（未実装） |
| 作業の監督（進行状況、承認、停止） | Web Console。進行状況と停止はTaskの詳細画面（2026-12-17実装）。承認の画面は、仕組みごと取り下げた（4.6） |
| 起動条件（スケジュール、イベント） | 自律実行の段階で、PubSubとNotificationとの連携を検討する |

エージェントのループ・計画・モデル選びの実行基盤は作らない（ADR-0155の決定3）。

### 8.1 タスク同士の関係

依存関係の実行管理（「AとBが終わったらCを始める」をminervaが順に起動する）は持たない。実行順を決めるのは計画であり、利用者側のエージェントの役割である（ADR-0155の決定3）。持てばワークフローエンジンを作ることになる。

親子関係（どのTaskがどのTaskを作ったか）だけを持つ。統制に要るためである。

| 用途 | 親子関係が無いと困ること |
|---|---|
| 片付け | 親の期限が来ても、子が作ったリソースが残る |
| 上限 | 子に親の上限を超える予算を渡せる |
| 追える | 「誰の依頼で」が子のTaskで途切れる |
| 停止 | 親を止めても子が動き続ける |

別のTaskの完了を待つには、Taskに共通の状態（`ResourceStatus`）を持たせ、待つツール（4.4）を使う。待つかどうかはエージェントが決める。依存関係を持つかは、自律実行（オーケストレーション）の段階で、必要が確かめられてから決める。

### 8.2 利用するOSS

| 対象 | 方針 | 理由 |
|---|---|---|
| 作業場所 | [kubernetes-sigs/agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox)はv1では使わない（下の結果） | SIG Appsのサブプロジェクトで、エージェントの隔離実行用のCRD（`Sandbox`、`SandboxTemplate`、`SandboxClaim`）を持つ。RuntimeClassでgVisorを選べ（ADR-0081と合う）、ネットワークポリシーの例もある。OrchestratorのCRD＋コントローラの作りとも揃う |
| 作業単位 | OSSを使わず、他のサービスと同じGo＋Postgresで作る | Temporal、Argo Workflowsなどのワークフローエンジンは、ループと実行順を持つ前提で、常駐が重い。Taskは状態の記録と期限での片付けだけで、8.1のとおり実行順を持たない |
| 外向き通信の制限 | 既定はCilium（本番のCNI）の拒否ルールで全て止め、選んだ場合はインターネットを許可する。宛先を絞る方法は未決定 | FQDN指定だけでは塞ぎきれない（8章） |
| LLMのキーの付け加え（後の段階） | Envoyの[credential injector](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/credential_injector_filter)を候補にする | 付け加える先は`Authorization`ヘッダー（Basic／Bearer）。`x-api-key`を使うLLMのAPIに対応できるかは未確認 |

**v1は採用せず、orchestratorがPodを作る**（2026-12-13決定。将来移る可能性はある。ADR-0161）。agent-sandbox v1.0.14をKindで動かした結果（2026-12-13、[スパイク結果](../spikes/agent-workspace-spike-results.md)）。

- APIは`v1beta1`。停止と再開、期限（`shutdownTime`）、ウォームプールがあり、コントローラは約47MBである
- **execのAPIは持たない。** Kubernetesのexecか、イメージに入れる認証の無いサーバー（`sandboxd`、未確認）を使う
- テンプレートの既定のNetworkPolicyはインターネットへの外向き通信をすべて許可するので、使わない
- ウォームプールはNamespaceをまたげないため、使うとEnvironmentごとに待機Podが要る

## 9. 対象外

- 運用者向けのサービスとツール
- `ai`サービスへの書き込み操作の追加
- minervaが作るエージェントのループやフレームワーク

## 10. 未決定

- 人の承認の状態をminerva側に持つ仕組み（4.6）。2026-12-19に取り下げた。必要になったら、MCP専用ではなく、IAMの権限の一時付与として別のADRで設計する
- 作業場所からのGitの認証と、ソースの受け渡し（5.1）。推奨案は、作業場所にGitの資格情報を置かず、手元からpushしてPRを出し、ソースは`ws.sh up`で送ること。プラットフォームには作らない。未承認
- 作業場所からの通信の宛先を絞るか、その場合にミラーや中継を持つか。v1は全拒否とインターネット許可の2つ（ADR-0161）。[ADR-0174](../adr/0174-workspace-reaches-only-named-application-ports-in-its-environment.md)（proposed）は、同じEnvironmentの指定したApplicationのポートだけに許可する案（利用者の中継も、一時的なミドルウェアも同じ仕組み）。CiliumのFQDN指定と`serverNames`では宛先を厳密に制限できない（8章）
- エージェント単位の上限と費用。外部型では費用が利用者側に残るため、中で動かす形にするときに見直す
- 作業場所の中でエージェントを動かすか（需要が出てから決める）
- Volume（永続ボリューム）。段階1（RWOでApplicationとJobにマウント）は実装済みで、設計は[application-execution-design.md](./application-execution-design.md)の3.7。段階2はRWXでWorkspaceにもマウントする。gVisorでのスパイクに合格してから（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)、accepted）
- `CreateWorkspace`にソース（Gitのリポジトリとref）の指定を足し、init containerが取得するか。読み取り用の短期トークンを主コンテナに見せずに使う案。7章の方針との整理が要る。ADRは未着手
- エージェント同士の連携（オーケストレーション）の形と、タスク同士の依存関係を持つか（8.1）。自律実行の段階で決める
- 即時停止のうち、ServiceAccountのエージェントと、Task単位の停止。今はSAのロールの取り消しか削除で、発行済みのトークンは最長10分残る
- マルチクラスタでの作業場所（ADR-0097）の実環境の経路。2台のKindの間では確認した（2026-12-13）

決定済み（以前は未決定だったもの）。

- エージェントの識別（4.2、ADR-0165）と、人のいない実行での認証（ADR-0166）
- 作業単位ごとの資格情報は採用しない（2026-12-18、ADR-0155の決定7を取り下げ）。境界はロール、上限、エージェント単位の停止に置く

次は、Phase 0の残りの項目である。2026-12-13に優先順位を決めた（リポジトリ所有者の決定）。順に、(1) 安全な変更（4.8、2026-12-14に実装）、(2) 呼び出しの頻度の上限（4.9、2026-12-14に実装）、(3) 作業の記録の保存期間と秘密の混入、(4) 継続的な評価と外部のエージェントへの案内。(3)は2026-12-14に決定・実装した（7.1）。(4)は2026-12-14に決定・実装した（下の「継続的な評価」と「外部のエージェントへの案内」）。

- エージェント単位の呼び出しの上限。利用者とクライアントの組の上限がそれにあたる（4.9、識別は4.2で解決済み）。
- 継続的な評価（2026-12-14決定・実装）。定期実行はせず、人が[`scripts/agent-eval`](../../scripts/agent-eval/README.md)でKindに対して代表シナリオを実行し、結果をTODOに残す。MCPのツール、説明、`Instructions`を変えたときに使う。定期実行には、LLMの鍵とKind相当の環境を持つCIが要り、費用に見合わない
- 外部のエージェントへの案内（2026-12-14決定）。`Instructions`と[MCPの利用ガイド](../guides/mcp-guide.md)にする。MCPのprompts・resourcesと、配布するスキルは持たない。`Instructions`だけでTaskを使い、デプロイまで進めた実績がある
- 実装の費用。TaskとWorkspaceのAPIを足すと、3言語のSDKとminerva-samplesも同じ変更で直す（AGENTS.md）。APIは小さく始める。
- 承認の仕組みと、エージェントの数の上限（ADR-0170〜0172）は、MCP専用の分岐を各サービスに置く形だったため取り下げた（ADR-0175）。安全はIAMのロールで守る
