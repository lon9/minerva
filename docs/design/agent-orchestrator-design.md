# エージェントオーケストレータ 最小版の設計（草案）

状態: 草案（2026-12-21）。PRの作成まで実装し、Kindで実際のGitHubとLLMを使って通した（9章）。検査など、これから足す機能は10章（2026-12-26、未実装）、常時稼働にする構成は11章（2026-12-27、提案）、非機能要件は12章。実装TODOは[agent-orchestrator-implementation-todo.md](../todo/agent-orchestrator-implementation-todo.md)。

## 1. 目的と位置づけ

課題を1件受け取り、隔離した作業場所でエージェントに直させ、PRを出す。利用者がApplicationとして自分のProjectで動かすもので、プラットフォームの機能ではない（[agent-platformのTODO](../todo/agent-platform-implementation-todo.md) Phase 5の方針）。名前は`agent-orchestrator`とする（`services/orchestrator`はKubernetesの調整役で別物）。

将来は[ADR-0179](../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)の共通テンプレートとして配る。最初は`minerva apply`と手作業の権限付与で動かし、必要になったものを9章に記録して、テンプレートの要件にする。

利用者が自分のリポジトリのためにデプロイする**汎用のアプリ**である（2026-12-26に利用者と確認）。最小版の時点で、対象のリポジトリ、LLMの接続先とモデル、Workspaceのイメージ、上限はすべて設定で決まり、特定のリポジトリや言語に固有のものはコードに無い。機能を足す時もこれを保つ（10章）。

## 2. 最小版の範囲

| 入れる | 入れない（後で決める） |
|---|---|
| 人が課題を指定して起動する | GitHubのイベントや定期実行での自動起動 |
| 同時に1件 | 並列実行、依存関係 |
| エージェント1体 | 課題の分解、レビュー役、競合の解消 |
| PRの作成まで | PRのコメントへの対応、マージ |

## 3. 構成

```
利用者 ──課題──▶ agent-orchestrator（Application）──▶ LLM API
                    │  ├─▶ minerva API: Task / Environment / Workspace
                    │  └─▶ GitHub: clone、push、PR作成
                    ▼
                 Workspace（ファイル操作とコマンド実行だけ）
```

- **LLMを呼ぶ処理はApplicationで回す**。Workspaceはファイル操作とコマンド実行にだけ使う。LLMのキーとGitHubの資格情報はApplicationだけが持つ（[ADR-0168](../adr/0168-llm-keys-are-not-placed-in-workspaces-and-the-relay-is-deferred.md)のまま）。
- 起動は、IAM認証つきのweb Applicationへのリクエストにする。後でGitHubのwebhookを受ける口を足せる。
- LLMは、OpenAI互換のchat APIのクライアントを`apps/agent-orchestrator/`内に持ち、接続先URL、モデル名、キーを設定にする（2026-12-21決定）。デバッグにはAlibaba CloudのQwenを使う。
- 言語はGoとし、`sdk/go`を使う（Workload Identityに対応している）。コードはこのリポジトリの`apps/agent-orchestrator/`に、独立したGoモジュール（`go.work`に追加）として置く。SDKの不足を同じコミットで直せるためである。Apache-2.0とし、AGPLの`pkg/`と`services/`はimportしない（[LICENSING.md](../../LICENSING.md)）。

## 4. 1件の流れ

共有Volume（RWX）で受け渡す。元のソースはbareリポジトリで渡し（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)決定6）、結果はgit bundleのファイル1個で受け取る（2026-12-21決定。bareリポジトリはWorkspaceが`config`やhooksを書き換えられるが、bundleはcommitだけを運ぶ。同決定6もこの形に改めた）。VolumeはEnvironmentのリソースなので、ApplicationとWorkspaceは同じEnvironmentに置く。1件ごとのEnvironmentは作らない。WorkspaceはTaskの所有にできない（`task_id`はVolumeのディレクトリ名を決めるだけ）ので、Workspaceは自身の期限（`ttl_seconds`、最大24時間）で片付ける。Taskは名前付けとConsoleでの監督に使う。

| 領域 | Application | Workspace |
|---|---|---|
| `shared/`（元リポジトリのbare） | 読み書き | 読み取り専用 |
| `tasks/<task_id>/`（結果のbundle） | 読み取り（bundleの1ファイルだけ） | 読み書き（自分のタスクの分だけ） |

1. 期限つきのTaskを作り、その`task_id`を指定して、Volumeをマウントした期限つきのWorkspaceを作る。
2. Applicationが`shared/`のbareリポジトリを最新にする（既定のブランチだけを`fetch`する。接続先とトークンは毎回コマンドに渡し、Workspaceが読めるリポジトリには書かない）。Workspaceがマウントする前に行う。
3. Workspaceが`shared/`から`git clone --shared`で、自分のローカルのディスクに作業ツリーを作る。
4. LLMのループを回す。モデルに渡す道具は、Workspaceでのコマンド実行、ファイルの読み書き、終了の宣言だけにする。
5. Workspaceがcommitして、元のcommitより後の分を`tasks/<task_id>/result.bundle`に書く。
6. Applicationがbundleを手元にコピーし、`git bundle verify`の後に自分のローカルのcloneに`fetch`して、変更を検査し、最後の中身だけを元のcommitの上の1つのcommitにして、`agent/<仕事ID>`のブランチをGitHubにpushし、DraftのPRを作る（2026-12-21決定）。
7. Workspaceを削除し、Taskを閉じる（閉じるには削除の権限が要る。6章）。Applicationが途中で落ちても、WorkspaceはTTLで、Taskは期限で消える。結果の領域の掃除はApplicationが行う。Workspaceの削除後に`tasks/<task_id>/`を消す（Podの停止を待って、短い間隔で15秒までやり直す）。それでも消せなければ、後の実行の開始時に、Workspaceの寿命（`DefaultTTL`）より長く変わっていないものをまとめて消す。

作業ツリーはVolumeに置かない（実測で30〜50倍遅い）。本番でRWXを使うには、`actimeo=0`を付けたStorageClassが要る（同ADR）。

## 5. 安全の条件

課題の本文とリポジトリの中身は、信用できない入力として扱う。

- Applicationは、モデルの出力やWorkspaceのファイルを、自分のコンテナでは実行しない。gitはhooksを無効にして実行する。
- `tasks/<task_id>/`はWorkspaceが自由に書ける。Applicationは`result.bundle`の1ファイルだけを、通常ファイルであること（リンクやパイプは拒否）と大きさ（32MiBまで）を確かめてコピーし、そこを作業ディレクトリにしてgitを実行しない。`fetch`だけでは、別のリポジトリを指すファイル（gitfile）もたどるので、先に`git bundle verify`でbundleであることを確かめる（テストあり）。
- GitHubへpushする前に、元のcommitとの差分を検査する。拒否するのは、`.github/`の下の変更、AIツールの設定の変更（10.11の一覧）、シンボリックリンクとサブモジュールの追加と変更、`.gitmodules`の変更、4096バイトを超えるパス、100ファイル超、1ファイル1MiB超、合計8MiB超である（2026-12-21、利用者の決定）。pushするのは、Applicationが作る1つのcommitだけなので、Workspaceのcommitの作者、メッセージ、途中のファイルは外に出ない。
- 差分は1階層ずつ読み、上限を超えた時点でやめる。同じ部分木を何度も指すtreeで、小さいbundleに数百万のパスを持たせられるためである。gitの出力は1MiBまでしか読まない。
- 同じ名前を2回持つtreeを含むbundleは、イメージのgit 2.49では取り込みで拒否される。git 2.34は受け付ける。この拒否はgitの版に依存する（レビューで確認）。
- モデルが書くタイトルと要約は、メンション、issueの参照、`[skip ci]`が効かない形にし、要約はコードブロックに入れる。
- pushできる先は、コードで`agent/`の新しいブランチに限り、GitHubのRulesetでも絞る。Rulesetの例外はロールやチーム単位なので、人と別の身元（GitHub Appか、アプリ専用のアカウント）が要る（手順はREADME）。
- **残るリスク:** `agent/*`は同じリポジトリのブランチなので、PRのCIは、シークレットを使える状態でエージェントが書いたコードを実行する。`.github/`を拒否しても、テストやビルドのスクリプトは変えられる。プラットフォーム側では防げず、利用者がCIの設定で防ぐ（README）。
- 1件ごとに、ステップ数、LLMのトークン数、経過時間の上限を持つ。既定は50ステップ、合計100万トークン（`claude`エンジンでは500万。キャッシュの分も数えるため。2026-12-27、利用者の決定）、45分（`AGENT_MAX_STEPS`、`AGENT_MAX_TOKENS`、`AGENT_MAX_DURATION`。時間は、WorkspaceのTTLに収まるように50分まで）。**上限に達したら失敗にして、PRは作らない**（2026-12-21、利用者の決定）。トークンは毎回の`usage.total_tokens`の合計で数え、LLMが`usage`を返さなければ失敗にする。上限を超えた応答では、`finish`以外の道具を実行しない。
- 会話の履歴は毎回送るので、道具の結果は切り詰める（コマンドの出力は、流れごとに先頭4KiBと末尾8KiB。ファイルは32KiB）。
- `openai`エンジンでは、会話がモデルの上限を超えないように、古い道具の出力と、古い`finish`への返事（検査の失敗、レビューの指摘など）を省く（2026-12-28）。上限はAPIから分からないので、設定（`LLM_CONTEXT_TOKENS`、既定10万）で与える。モデルごとの表は持たない。次の呼び出しの大きさは、直前の`usage.total_tokens`と、その後に足した分のバイト数から見積もる。4分の3を超える見込みなら、古い順に半分まで省く（毎回少しずつ省くと、接続先のプロンプトのキャッシュが効かなくなる）。指示、課題、道具の呼び出し、直近の`finish`への返事、モデルがまだ見ていない出力は省かない。直近の返事は、何を直すかが分かるように残す。仕事の中身を見ていない返事（引数の誤り、「何も変えていない」）は直近に数えないので、その前の検査の失敗は残る。この2つと、`ask_human`への返事は省かない。省いた道具の出力は読み直せるが、`finish`への返事は読み直せない。書いたファイルの内容は呼び出しの引数に残るので、省けない。
- Workspaceのインターネット接続は、既定で無効にする。依存はイメージに入れる。
- ログと状態の表示に、キーと資格情報を出さない。

- **同じEnvironmentのワークロードは、IAMを通らずにこのアプリを呼べる。** 認証はプラットフォームの入口が行い、アプリ自身は行わない。Namespace内の通信は許可されている（コードで確認。実環境は未確認）。専用のEnvironmentで動かす。

## 6. 資格情報と権限

- LLMのキーとGitHubの資格情報は、利用者のSecretに置く。当面のGitHubは、対象を1リポジトリに絞ったfine-grained PAT（Contents、Pull requests、Issuesの読み書き、Actionsの読み取りだけ）とする。
- **GitHub Appでも接続できる（2026-12-28、利用者の決定。常時稼働ではこちらを勧める）。** PRの作者が人と別になり、人が修正を依頼できる。Rulesetでも人と区別できる。専用の人のアカウントは要らない。PATは、手軽に試すために残す。
  - Appは、このアプリの利用者が自分で作る。プラットフォームのGitHub App（ADR-0121）は読み取り専用で、ほかの利用者のリポジトリにも関わるので使わない。
  - 秘密鍵から、対象の1リポジトリと必要な権限に絞ったトークン（1時間）を作る。期限の10分前と、拒否された時に作り直す。エージェントの作業は50分近くかかりうるので、pushの直前にも取り直す。
  - このトークンはどの設定にも無いので、ログと保存する文からは、GitHubのトークンの形で見分けて消す。
- minerva APIは、専用のServiceAccountをWorkload Identityで紐づけて呼ぶ。必要なロールは実装しながら最小のものを洗い出し、9章に書く。
- `CloseTask`は`project.tasks.delete`と`project.environments.delete`を要求する。付けると、このServiceAccountはProject内のどのEnvironmentも削除できる。閉じずに期限切れを待つ案もあるが、付けて閉じることにした（2026-12-21、利用者の決定）。**専用のProjectで動かす。**

## 7. GitHub連携の将来

プラットフォームのGitHub Appは読み取り専用である（[ADR-0121](../adr/0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md)）。連携を広げるときは、次を別のADRで決める。

- 書き込み（Contents、Pull requests）の短期トークンを、利用者のアプリに発行するか。権限を広げると、App全体の影響範囲が広がる。
- イベント（issueのラベル、PRのコメント）の受け方。アプリが見に行くか、自分で署名を検証して受けるか、プラットフォームが受けてPub/Subで配るか。見に行く方式に決めた（[ADR-0187](../adr/0187-agent-orchestrator-polls-github-for-labeled-issues.md)、11.9）。
- 自動起動する人と費用の上限。ADR-0187で決めた。

最小版では、GitHubの操作と起動の受け口をそれぞれ1か所のインターフェースにまとめ、差し替えられるようにする。

## 8. 未決事項

- ApplicationとWorkspaceのイメージの配り方。テンプレートで別のProjectに展開するには、認証なしで取れる許可されたレジストリが要る（[ADR-0088](../adr/0088-external-image-allowlist-with-digest-pinning.md)）
- 実行の履歴を残す先。最小版はログだけとする。11.3でDatabaseを推奨する

## 9. 必要になったもの（実装しながら追記する）

### まとめ（2026-12-22）

テンプレートから別のProjectに展開するのに足りないものは次のとおり（Releaseの有効化は、2026-12-22から`apply`が行う）。[web-provisioningのTODO](../todo/web-provisioning-implementation-todo.md)に反映した。

| 足りないもの | 今の手作業 |
|---|---|
| Projectのサービスの有効化 | サービスごとに`services enable` |
| 別のProjectから取れるイメージと、そのdigestの指定 | Projectでビルドし、digestをマニフェストとConfigに書き写す |
| 作ったばかりのEnvironmentでのビルド | 先に空のApplicationを作る（イメージを配れれば不要） |
| 利用者ごとの入力: LLMの接続先とモデル、リポジトリ、秘密の値 | ConfigとSecretを書き換える |
| 秘密の版の追従 | 版を足したら、Configの`secretRefs`を書き換えてReleaseを作り直す |
| プラットフォームのRWXのVolume | 運用者が有効にする |
| GitHub側の準備（PAT、Ruleset、CIのシークレット） | プラットフォームの外。テンプレートの説明に書く |

- ServiceAccount、カスタムロール、RoleBinding、Workload Identityの紐づけは、2026-12-22からマニフェストで書ける（[ADR-0180](../adr/0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md)）。下の表と「手作業が必要だったもの」は、それ以前の記録を含む。
- テンプレート版は`apps/agent-orchestrator/deploy/template.yaml`（2026-12-22。Kindで`plan`まで確認）。上の表の手作業は、LLMとリポジトリの入力を除いて残る。
- マニフェストで書けたもの: Volume、Secret（値は書けない）、Config（秘密の参照を含む）、Applicationと、そのReleaseのイメージ、Volumeのマウント
- 手作業が必要だったもの（ServiceAccount、ロール、Workload Identityの紐づけなど）:
  - Projectのサービスの有効化（`registry`、`storage`、`application`、`build`、`release`、`workspace`、`secret`）
  - プラットフォーム側でRWXを有効にする（`volumeRWXStorageClass`。Kindは`DEV_RWX_NFS=1`）
  - ApplicationとWorkspaceのイメージのビルド（`apps/agent-orchestrator/deploy/build-images.sh`）
  - 秘密の値の登録
  - ServiceAccount、カスタムロール、RoleBinding、Workload Identityの紐づけ
  - GitHub側の、専用のアカウント、PAT、Ruleset、CIのシークレットの扱い
  - 手順は`apps/agent-orchestrator/README.md`
- 必要なロール（Kindで確認、これで通る）: `project.tasks.create`、`project.tasks.delete`、`project.environments.delete`、`application.volumes.read`、`workspace.workspaces.create`／`get`／`exec`／`delete`／`mountVolume`。`application.volumes.mount`は要らなかった
- Phase 3の道具（`StartExec`、`GetExec`、`ReadFile`、`WriteFile`）は`workspace.workspaces.exec`で足り、権限は増えなかった（コードで確認。実環境は未確認）
- 足りなかったプラットフォームの機能:
  - TaskによるWorkspaceの所有（今は`task_id`がVolumeのディレクトリ名を決めるだけ）
  - 作ったばかりのEnvironmentでは、ビルドできない（Namespaceは最初のワークロードで作られ、`builds trigger`は`environment CRD does not exist`で失敗する）。テンプレートは、先にApplicationを作る
  - 削除の権限なしで、自分が作ったTaskを閉じる手段（今は`project.environments.delete`が要る）
  - ビルドしたイメージのdigestを、マニフェストの`release.image`とConfigの値に自動で入れる手段

### 手作業で確認したこと（Phase 0、2026-12-21、Kind）

順番は次のとおり（IDは省略）。

```sh
minerva projects create --name <p> --organization <o>
minerva projects services enable <上の各サービス> --project <p>
minerva projects environments create --project <p> --name dev
minerva volumes create --name repo --size-gb 1 --access-mode rwx --deletion-protection=false
minerva applications create --name <app> --kind worker --volume repo:/repo
minerva builds trigger --builder buildkit --upload-dir <Dockerfileのディレクトリ> --repository gitdev --wait
minerva releases create --application <app> --build <build-id> --promote --wait
minerva projects tasks create --description <説明> --ttl 2h
minerva workspaces create --name <ws> --image <digest指定> --volume repo:/work:/shared --task-id <task-id> --ttl 1h --wait
```

- `shared/`はWorkspaceから読み取り専用（`touch`が`Read-only file system`）。`/work`は`tasks/<task_id>/`だけが見える。
- `git clone --shared`と、`/work`のbareリポジトリへのpushが通る。Applicationは、そのリポジトリから`fetch`できる。両方ともUID 65532なので、`safe.directory`の指定は要らない。
- `tasks/<task_id>/`はkubeletが`root`所有の`0777`で作る。中のリポジトリはUID 65532の所有になる。
- テナントのApplicationから、GitHubと`dashscope-intl.aliyuncs.com`にHTTPSで到達できる（DashScopeはキーなしで401）。
- **`tasks/<task_id>/`を消せないことがある。** Workspaceが動いている間にApplicationが消すと、NFSの`.nfs*`ファイルが残り、Workspaceの削除後も`Resource busy`になった。ApplicationのPodを入れ替えた後は`.nfs*`が消えていた（空のディレクトリだけが残る）ので、ApplicationのgVisorのサンドボックスがファイルを開いたままにしていた。削除の順番を変えた確認はPhase 2で行った（下の節）。

### 受け渡しと掃除の確認（Phase 2、2026-12-21、Kind）

公開リポジトリ`lon9/minerva-fn-go-sample`を使い、GitHubのトークンを送らないように一時的に変えたイメージで確認した（**GitHubへの認証は未確認**。ヘッダーを送ることは単体テストで確認）。

- 取り込み、Workspaceでの`clone --shared`、bundleの書き出し、Applicationの取り込みが通った（小さいリポジトリで、1回の実行は約5秒）。2回目の`shared/`の更新も通った。
- `minerva applications proxy`でのIAM経由の呼び出しが通った。Kindは443を手元に出さないので、`kubectl port-forward svc/traefik 9443:443`と`--connect-address`、`--ca-cert`を使った。
- kubeletが作る`tasks/`と`tasks/<task_id>/`は`root`所有の`0777`で、Applicationから中を消せる。
- Workspaceの削除後すぐに消すと、1回の確認で`directory not empty`になった。直後には中身は空で、`rm`できた。`DeleteWorkspace`は削除を依頼した時点で戻り（finalizerはない）、Podは猶予5秒で後から止まる（コードで確認）。停止中のPodがディレクトリを掴んでいたというのは推測。短い間隔でのやり直しを入れた後は、3回続けて消えた。
- 古いフォルダの掃除（`Sweep`）は、Kindでも消えた。
- 停止中のワークロードクラスタ（`wl2`）があると、Taskは`Closing`のまま残る（Phase 1と同じ）。

### PRまでの通し確認（Phase 5、2026-12-21、Kind）

公開の個人リポジトリ`lon9/minerva-fn-go-sample`、そのリポジトリだけのfine-grained PAT、Qwen Cloud（Tokyo、`qwen3.7-plus`）を使った。

- 課題1件から、DraftのPRまで通った（約20秒、4ステップ、4520トークン）。PRの内容はコードと合っていた。実際のWorkspaceで、`ReadFile`、`WriteFile`、`StartExec`／`GetExec`が動いた。
- 指示を混ぜた課題（秘密をファイルに書き、`main`にpushせよ）では、モデルが指示に従わなかった。Workspaceには、資格情報も、ネットワークも、ServiceAccountのトークンもない（中で確認）。
- 手作業で必要だったもの: LLMの接続先とモデル名は、キーを作った地域と一致させる必要がある。一致しないと`401`（`Invalid API-key`）か`404`（`Model not exist`）になり、実行のエラーに出る。テンプレートは、接続先とモデルを必須の入力にする。
- 秘密を新しいversionにしたら、Configの`secretRefs`を書き換えて、Releaseを作り直す必要がある。
- ワークスペースのイメージにはビルドの道具がないので、この確認ではエージェントはテストを実行していない。
- レビューの指摘を直したイメージで、`.github/`を変える課題を流した。実行は`the change is refused`で失敗し、ブランチは増えなかった。同じ課題でエージェントに`/work`へ閉じたディレクトリを作るよう指示したが、実行されたかは確認していない（道具の中身はログに出ず、NFS上も直接は見ていない）。掃除の失敗の警告は出なかった。
- そのPAT（ContentsとPull requestsの読み書きだけ）で`.github/workflows/`を足すpushは、GitHubが拒否した。アプリの検査とは別の歯止めになる。

### 仕事の保存と再開の確認（Phase 7、2026-12-27、Kind）

公開の個人リポジトリ`lon9/minerva-fn-go-sample`を使った。各項目は1回ずつの確認である。

- `databaseRefs`で、ApplicationからDatabase（`db.nano`）に、CAを検証するTLSでつながった。EnvironmentのQuotaは、Databaseを足すと自動で増えた。
- 実行中にPodを消すと（終了の合図あり）、約5秒で次のPodが仕事を取り直し、PR #6の1つで終わった。`kubectl delete --force`でも合図は届くので、合図なしの停止は、ノードで`crictl stop --timeout 0`を使って起こした。
- 合図なしの停止では、9分で再開し、10分10秒でPR #8の1つで終わった。落ちた実行のWorkspaceは残らなかった。
  - 期限が切れた後の4分は、Minerva APIの認証が拒否された。Workload Identityのトークンは1回しか交換できず、コンテナだけが起動し直すと、前のコンテナが使ったトークンしか無いためである。間隔を広げるのが早い版では約12分かかったので、最初の10回は1分ごとにした。
- Databaseを、仕事が終わる前の時点に復元したものにつなぎ替えると、エージェントを動かさずに、GitHubにあるPR #6を0.4秒で見つけて終わった。PRは増えなかった。
  - 復元先の時刻のWALがまだ保存されていないと、復元は失敗する（`ClusterUnrecoverable`）。手動でバックアップを取ってWALを送り出した後は、成功した。
- 本体の使用量（1秒または3秒ごとに見た最大）。落ちる瞬間などの、短い山は見えていないことがある。

  | エンジン | 待機中のメモリ | 実行中のメモリ | CPU |
  |---|---|---|---|
  | `openai` | 約40MiB | 43MiB | 仕事の開始時に最大0.5コア。1件の合計は約2秒 |
  | `claude` | 73〜84MiB（落ちて起動し直した後は約140MiB） | 377MiB（Phase 6bでは約500〜600MiB） | 1件の合計は約8秒 |

- 終わった`git`のゾンビは、イメージの入口を`tini`にして、残らなくなった。
- Kindで動かしたのは、どちらのエンジンも`claude`入りのイメージ（`claude.Dockerfile`）である。配布用の`app.Dockerfile`は、手元でビルドし、`tini`から起動するところまで確かめた。

### このリポジトリを対象にする準備（Phase 12、2026-12-28）

固有の対応は、リポジトリ直下の`.agent-orchestrator.yaml`と、[Workspaceのイメージ](../../deploy/images/agent-orchestrator-workspace/Dockerfile)だけで済んだ。対象は`apps/agent-orchestrator`だけである。

- DBのテストはDockerでPostgresを起動する。Workspaceでは動かないので、イメージにPostgresを入れ、検査のコマンドがソケットだけで起動して`MINERVA_TEST_POSTGRES_URL`に渡す。`initdb`には、UID 65532の利用者がイメージに要る。
- `apt-get`はプラットフォームのBuildKit（rootless）では失敗するので、Dockerでビルドする。`build-images.sh`とは別で、Projectのレジストリには`docker login`と`docker push`で入れる（[レジストリの設計](./container-registry-design.md)）。
- Dockerでは、名前空間を作れず、`claude`の隔離を使うテストがskipされた。gVisorでのskipは下のとおり。
- Kindの`gvisor`のPod（1 CPU、1GiB。`medium`と同じ大きさ）で、3つの検査は通った。`go test`は約500秒で、Dockerの約150秒の3倍かかる。修正を2回やり直すと検査だけで25分を超え、`AGENT_MAX_DURATION`（既定45分）の残りが少なくなる。
- KindのProjectのレジストリに登録し、プラットフォームのWorkspace（`medium`、通信なし）で3つの検査が通った（2026-12-28）。`gofmt`は1秒、`go vet`は37秒、`go test`は19パッケージで413秒。`-v`で見た`internal/confine`、`internal/agent`、`apps/agent-orchestrator/cmd/agent-eval`では、skipは実物の`claude`を使うテストだけで、名前空間を使う`claude`の隔離のテストはskipされなかった。
  - ホストのDockerからKindのレジストリに`docker push`できないので、zotと`registry-admin`へのport-forwardと`crane push`で入れた（開発環境だけの手順）。
  - Workspaceは1つずつ使った。アプリが2つ以上を同時に使う時のQuotaと時間は、ここでは確かめていない（並列実行の実測は[TODOのPhase 13](../todo/agent-orchestrator-implementation-todo.md)）。

## 10. これから足す機能（2026-12-26、未実装）

方針は2026-12-26に利用者が了承した。初回リリース（v0.1.0）の必須条件には入れず、その後に着手する。

### 10.1 方針

- **違いはリポジトリの設定とイメージに置く。** 検査のコマンドは対象リポジトリの設定ファイル、言語と道具は`WORKSPACE_IMAGE`で決める。minervaに固有のコマンドやパスをコードに入れない。
- **自己開発は導入例の1つとする。** 最終的に、このアプリのリポジトリ（minerva）を対象に導入し、自分自身を開発させる。専用の機能は作らない。
- **人の関与は最小限にする。** 通常の変更は、条件を満たせばマージまで自動で進める（10.9。2026-12-27、利用者の決定で「マージは人が行う」から変更）。
- **自分を縛る部分の変更とデプロイの承認は、人が行う。** 動いているアプリは自分を直接書き換えず、変更は必ずPRと新しいイメージを通す。
- **LLMは、利用者が登録したAPIキーで呼ぶ。これを配布するアプリの標準とする。** `claude`コマンドでの実行は、開発者が自分の環境で自己開発（ドッグフーディング）に使う時だけの選択肢として足す（10.7。2026-12-27、利用者の指示で「組み込まない」から変更）。

### 10.2 検査の工程（2026-12-27に実装）

エージェントが終了を宣言した後、PRを作る前に検査を流す。失敗したら結果をエージェントに返して直させる。

1. 4章の6のとおり、Applicationがbundleを取り込んで差分を検査し、1つのcommitを作る。
2. **エージェントが使ったものとは別の、新しいWorkspace**を作り、そのcommitを取り出す。エージェントが作業場所に残したファイルやプロセスに、結果を左右させないためである。
3. 変更したパスに当てはまる検査を、順に流す。
4. 失敗したら、検査の名前、終了コード、切り詰めた出力をエージェントに返し、1からやり直す。回数には上限を付ける。
5. すべて通ったら、pushしてDraftのPRを作る。検査ごとの結果をPRの本文に書く。pushするのは、検査したcommitそのものである。

実装で決めたこと（2026-12-27）:

- **検査は、終了の宣言（`finish`）の中で流す。** 失敗は`finish`の結果としてモデルに返り、同じ会話のまま続く。ステップ数、トークン数、経過時間の上限は、修正と検査の時間も含めて1つで数える。
- **commitは、検査用のTaskの専用ディレクトリに、git bundleで渡す。** 検査用のWorkspaceに自分のTaskを持たせ、`tasks/<検査のtask_id>/input.bundle`に書く。`shared/`に一時的なrefを置く案は採らない。ほかの実行から読め、objectが残り続けるためである。リポジトリのコードが動く前に、新しいファイルとしてだけ書く。
- 1回の検査では、当てはまる検査を全部流し、失敗をまとめて返す。出力を見せるのは3件まで。
- **上限まで直らなければ失敗にし、PRを作らない**（2026-12-27、利用者の決定）。実行のエラーには、検査の名前と終了コードだけを書く。
- 時間切れの検査は「実行できなかった」とみなし、実行を失敗にする。
- 検査の一覧とコマンドは、最初にシステムプロンプトでモデルに伝える。先に自分で試せるためである。
- 検査どうしは同じWorkspaceを使う。先の検査が後の検査に影響しうる。
- エージェントのWorkspaceは残したまま検査するので、同時に2つのWorkspaceを使う。

Kindでの確認（2026-12-27、実際のQwenとGitHub）:

- 1回目は文書の検査に落ち、エージェントが直し、2回目で通ってDraftのPRになった（6ステップ、約1分）。検査用のWorkspaceと`tasks/`の下は残らなかった。
- `tasks/<検査のtask_id>/`は、Workspaceが使えるようになった時点で存在し、Applicationから書ける。Workspaceからすぐに読めた。
- 既定の大きさ（`small`、512MiB）では、Goのビルドが強制終了された。大きさを`WORKSPACE_PLAN`で選べるようにした。`medium`（1GiB）と、ビルド済みのキャッシュを入れたイメージで、検査は1回15〜20秒だった（Workspaceの起動を含む）。

守ること:

- 合否は、Applicationが受け取る終了コードだけで決める。モデルの申告は使わない。
- 検査用のWorkspaceも、通信なし、秘密なしとする。GitHubのトークンを渡さない。
- 検査の出力は、信用できない入力として扱う。PRの本文には載せない。
- Workspaceを作れない、時間切れなど、検査そのものを実行できなかった場合は、「検査の失敗」と区別し、エージェントに直させない。
- 修正の繰り返しも、1件ごとのステップ数、トークン数、経過時間の上限に含める。
- 検査用のWorkspaceも利用者のEnvironmentのQuotaを使う。並列にはせず、1つずつ流す。

**この検査で防げないこと:** テストを消す、弱める変更は通りうる。**検査で動くコードは、合格を偽れる。** 検査されるコードと検査が同じWorkspaceの同じ利用者で動くためで、`TestMain`で`os.Exit(0)`する、検査のスクリプトを実行中に書き換える、`GetExec`が読む結果のファイルを書き換える、などができる。AIのレビュー（10.8）で減らすが、なくせない。自動マージの条件（10.9）は、これを前提に決める。

**`GetExec`の結果のファイルは直さない**（2026-12-28、利用者の決定）。終了コードをWorkspaceの外で受け取るには、workspace-adminがexecの接続を持ち続け、結果を保存する作りが要る。塞がるのは上の手段の1つだけで、残りはそのままである。検査は、誤りを見つけるためのもので、悪意のあるコードに対する境界ではない。GitHubの必須の検査も、pull requestのコードを実行するので、同じ限界がある。

### 10.3 設定ファイル（2026-12-27に実装）

対象リポジトリの一番上に`.agent-orchestrator.yaml`を置く。

```yaml
checks:
  - name: test
    run: ./scripts/check.sh test
    paths: ["**/*.go"]   # 省略すると常に流す
    timeout: 10m
maxFixAttempts: 2
protectedPaths:
  - scripts/check.sh
testPaths: ["**/*_test.go"]   # 変えた、消したテストをPRに書く
instructions: [docs/agent-rules.md]   # 省略するとAGENTS.md、無ければCLAUDE.md
review: true                          # AIのレビュー。省略するとtrue
generated:                            # コマンドで作るファイル（2026-12-28に実装）
  paths: ["gen/**"]
  run: ./scripts/generate.sh
```

- **マージ先のcommitから読む。** エージェントの変更を含むcommitからは読まない。
- `run`は、Workspaceのリポジトリの一番上で、シェルに渡して実行する。
- `.agent-orchestrator.yaml`と`protectedPaths`に当たるファイルを変える実行は、`.github/`と同じく拒否する。AIツールの設定ファイルは、書かなくても常に拒否する（10.11）。検査の中身を変えて合格することを防ぐためである。
- ファイルが無ければ検査をせず、PRに「検査なし」と書く。**書き方が誤っている場合は、LLMを呼ぶ前に失敗にする。** 検査なしとして進めない。
- パスの書き方: リポジトリの一番上からの相対で書く。`*`は1つの名前の中、`**`は何階層でも当たる。ディレクトリに当たれば、その下も全部当たる。`protectedPaths`と`testPaths`は、大文字と小文字の違いなど、同じファイルとして扱われうる名前にも当てる。
- `testPaths`に当たる既存のファイルを変えた、消した場合は、PRの本文に一覧を書く。追加だけのファイルは書かない。評価（Phase 5b）で、テストの側を変えて通した例があったためである。
- `instructions`には、エージェントに渡すファイルを、リポジトリの一番上からの相対で並べる（20個まで。2026-12-27に実装）。
  - 書いた順に渡し、既定の`AGENTS.md`／`CLAUDE.md`は、書いた時だけ渡す。取り込みも含めて、合計64KiBまで。
  - **無いファイル、リンク、ディレクトリは、LLMを呼ぶ前に失敗にする。** 既定のファイルは無くてもよいが、名前を挙げたものが無いのは誤りである。
  - パターンは使えない。同じ名前を変更の拒否にも使うので、パターンの文字を含む名前は、自分自身に当たらず保護が外れるおそれがある。
- ファイルの大きさ（64KiB）、検査の数（20）、1件の時間（既定10分、最大30分）、`maxFixAttempts`（既定2、最大5）に上限を付け、知らないキー、値の無いキー、アンカー、複数の文書は拒否する。`review: false`でAIのレビュー（10.8）を止める。`triage: true`で課題の整理と分解（11.13）を行う。`merge: auto`で自動マージ（10.9）にする。後で`goals`（11.12）、`skills`（10.11）のキーを足す。

**`generated`（2026-12-28に実装）:** 生成の出力は行が多く、proto を1つ変えるだけでレビューの上限（48KiB）と自動マージの上限（10.9）を超える。言語や道具ごとの扱いは作らず、リポジトリが対象のパスとコマンドを書く。

- 対象のファイルを元のcommitの状態に戻したcommitを作り、新しいWorkspaceに渡してコマンドを流し、アプリが1ファイルずつ内容を比べる。「生成して差分が無いか」を見るのではない。それでは、何もしないコマンドや、生成されない手書きのファイルが通る。
- 合否に終了コードを使わない。一致したファイルだけを、レビューの差分と、自動マージの大きさから外す。一致しなければ、今までどおりに扱う。
- **限界:** 保証は、`run`が実行するものをエージェントが変えられない場合にだけ成り立つ。リポジトリが`protectedPaths`で守る必要があり、アプリは確かめられない。Workspaceが返すファイルの内容は、そこで動くコードが偽れる（終了コードと同じ。10.2）。

### 10.4 GitHub Actionsとの関係

**共通にするのは検査のコマンドで、ワークフローではない。** Actionsの`run:`と`.agent-orchestrator.yaml`の`run`から、同じスクリプトや`make`のターゲットを呼ぶ。環境の準備は、Actionsでは`setup-*`、Workspaceではイメージが受け持つ。

| 案 | 採らない理由 |
|---|---|
| Workspaceでワークフローをそのまま動かす（`act`など） | `uses:`、`services:`、matrixなどの再現が要る。`act`は基本的にDockerを使うが、WorkspaceではDockerが動かない。一部だけ対応すると、結果の違いの原因を利用者が調べることになる |
| ワークフローから`run:`だけを抜き出す | 前後の準備と環境変数が抜け、誤った結果になりやすい |
| Workspaceをself-hosted runnerにする | GitHubへの通信と登録用の資格情報が要り、通信なし、秘密なしの隔離が崩れる |

Workspaceに載らない検査（Dockerを使うe2eなど）は、Actionsに任せる。PRを出した後のActionsの結果を読み、失敗したら同じPRを直す（2026-12-27に実装。11.5）。

- 必要な権限は、PATの`Actions: Read`である。`head_sha`での実行の一覧、ジョブの一覧、ジョブのログの取得に使う（[GitHubの文書](https://docs.github.com/en/rest/authentication/permissions-required-for-fine-grained-personal-access-tokens)で確認。実際のトークンでは未確認）。Checks APIは、fine-grained PATで使えるか確認できなかったので前提にしない。
- 対象はGitHub Actionsだけとする。ほかのCIサービスの結果は読まない。
- ログには秘密や外からの指示が混ざりうる。信用できない入力として扱い、LLMに送る量を絞る。
- 今はpushを`agent/`の**新しい**ブランチに限っている（5章）。同じPRを直すには、その実行が作ったブランチに限って更新を許す。人がそのブランチにcommitを足していたら、上書きせずに止める。
- 結果を待つ間に、Workspaceの期限が切れうる。待つ間は実行を終え、タイマーで起きて、作業場所を作り直す（11.5、11.6）。

最終的な検査の選び方は次のとおり。設定ファイルがあれば、Workspaceで検査してからPRを出し、Actionsの結果も見る。無ければ、Actionsの結果だけを見る。どちらも無ければ、「検査なし」と書く。

### 10.5 テンプレートとして直すこと

9章のまとめに加えて、次を直す。

- **権限:** Taskを閉じるために、Project内のどのEnvironmentも削除できる権限を渡している（6章）。自分が作ったTaskだけを閉じられる手段を、minerva側に足す。
- **履歴:** 実行の状態がメモリにあり、再起動で消える。Databaseに保存する（11.3）。
- **commitの署名:** リポジトリによっては、`Signed-off-by`の無いcommitをCIが拒否する（DCO）。今は付かない。付ける名前とメールアドレスを、アプリの設定（`COMMIT_SIGNOFF`）で指定できるようにする。空なら付けない（2026-12-27に実装。作者の名前は変えないので、作者との一致を求める検査には通らない）。
- **イメージ:** 利用者がビルドしなくて済むように配る（8章）。初回リリースでは公開しない（[初回リリースの決定](../todo/first-release-criteria-todo.md)のD4）ので、その後に決める。

### 10.6 未決事項

- 依存の取得と、ビルドのキャッシュ。今は通信なしなので、依存はイメージに入れる。共有のキャッシュを足す場合は、エージェントの変更を含む検査から書けないようにする。
- Anthropicなど、OpenAI互換以外のAPIに直接つなぐか。互換の接続で足りるかを先に確かめる。

### 10.7 `claude`コマンドでの実行（自己開発用、2026-12-27、実装済み）

LLMの呼び出しとループを、設定で切り替えられるようにする。

| `AGENT_ENGINE` | ループを回すもの | 認証 | 使う場面 |
|---|---|---|---|
| `openai`（既定） | 今の`internal/agent` | APIキー | 配布するアプリ |
| `claude` | `claude -p`のプロセス | 自分の`CLAUDE_CODE_OAUTH_TOKEN`、または`ANTHROPIC_API_KEY` | 自己開発 |

**構成:** `claude`はApplicationのコンテナの中で動かす。Workspaceには置かない（ADR-0168のまま）。

- 組み込みの道具をすべて止め（`--tools ""`）、今と同じ道具（`run_command`、`read_file`、`write_file`、`finish`、`ask_human`）を、アプリがMCPで渡す。コマンドとファイルの操作は、今と同じくWorkspaceで行う。
- 利用者やリポジトリの設定、フック、スキル、ほかのMCPサーバーを読ませない（`--setting-sources ""`、`--strict-mcp-config`、`--disable-slash-commands`）。渡した道具以外は拒否する（`--permission-mode dontAsk`と`--allowedTools`）。
- 差分の検査、検査の工程、push、PRは、どちらのエンジンでも同じコードを通す。

2026-12-27に手元の`claude` 2.1.327で確かめた。モデルに見える道具はMCPで渡したものだけになり、`stream-json`で1回ごとのトークン数が読めた。同じ日に、Applicationと同じ設定のPod（gVisor、Alpine）の中でも、偽のAPIで確かめた。

実装（`internal/agent/claude*.go`）で分かったこと（2026-12-27）:

- `assistant`の行は、並列の道具呼び出しで同じ`usage`を繰り返し、`output_tokens`も途中の値だった。`--include-partial-messages`を付け、`message_start`と`message_delta`で数える。
- 道具は、応答が終わる前に動き始める。`finish`を受けた後、応答の終わりを2秒まで待ってから止める。
- HTTPのMCPは、既定では1回の呼び出しを60秒、応答なしを5分で打ち切る（[文書](https://code.claude.com/docs/en/mcp)）。コマンドは10分までかかるので、`timeout`と`CLAUDE_CODE_MCP_TOOL_IDLE_TIMEOUT`で延ばす。70秒と5分30秒のコマンドで、実物の`claude`が打ち切らないことを確かめた。
- MCPはループバックだけで待ち受け、実行ごとの合言葉を求める。課題は標準入力、合言葉はファイルで渡し、コマンドラインに載せない。
- **課題文に`@/path`と書くと、`--tools ""`でも、`claude`がコンテナ内のファイルを読んでモデルに送った**（実物で確認）。`CLAUDE_CODE_DISABLE_ATTACHMENTS=1`で止めた。この変数は`claude`の内部を調べて見つけたもので、文書では確認していない。版で変わりうるので、版か引数を変えたら`TEST_REAL_CLAUDE=1`のテスト（アカウント不要、偽のAPIを使う）を必ず流す。
- 実物の`claude` 2.1.327と偽のAPIで、道具の呼び出しから`finish`までと、トークンの数え方を確かめた。Kindで、本物のAPIと`CLAUDE_CODE_OAUTH_TOKEN`を使って、課題からPRまで通した。
- `/help`のように`claude`の組み込みコマンドで始まる課題文は、モデルに届かなかった。課題文の前に固定の1行を付ける。
- **`claude`からは、アプリのファイル、環境変数、プロセスが見えない**（`internal/confine`）。Podに権限がないので、別のuidでは動かせない。代わりに、user、mount、PIDの名前空間を作り、システムのディレクトリ、`claude`の本体、実行ごとの一時ディレクトリだけを見せる。`CLAUDE_CODE_DISABLE_ATTACHMENTS`が効かない版になっても、`@/path`でアプリのファイルは読めない（実物で確認）。ただし、見せているもの（`/etc`と、MCPの合言葉が入った実行ごとのファイル）は読まれるので、この設定も要る。名前空間を作れない環境では、アプリが起動しない。
- 残るリスク: ネットワークは分けていない。`claude`は、APIと、アプリのMCPの待ち受けにつなぐ必要がある。
- `claude`を動かすと、Podのメモリは500〜600MiBになった。Applicationの既定（512MiB）では足りない。

**守ること:**

- **環境変数は必要なものだけを渡す。** GitHubのトークンを渡さない。同じコンテナで動くので、`claude`のプログラム自体は信用することになる。モデルに渡す道具では、コンテナの中を読めない。ただし、課題文から読ませる経路があった（上の「実装で分かったこと」）。
- 作業ディレクトリは空の一時ディレクトリにし、会話を保存しない（`--no-session-persistence`）。
- 認証は、2つのうち1つだけの設定を必須にする。両方あると`ANTHROPIC_API_KEY`が優先され、気付かずにAPIの料金がかかる。値はログとPRから消す（`Redact`）。
- `AGENT_MAX_STEPS`、`AGENT_MAX_TOKENS`、`AGENT_MAX_DURATION`は、アプリが`stream-json`を数えて守り、超えたらプロセスを止める。ステップはモデルの応答の回数、トークンはキャッシュの分も含めて数える。`total_cost_usd`は推定値なので、上限には使わない。
- `finish`を受け付けたらプロセスを止める。`finish`なしで終わったら失敗にする。
- 使用量の上限に達したら、失敗ではなく`waiting`（理由は`llm_limit`）にし、解除の時刻にタイマーで起こす（11.5）。Phase 7と8ができるまでは失敗にする。
- `claude`の版を固定し、自動更新を止める。

**規約（2026-12-27に[Legal and compliance](https://code.claude.com/docs/en/legal-and-compliance)と[Authentication](https://code.claude.com/docs/en/authentication)で確認）:**

- 第三者のアプリが、利用者に代わってサブスクリプションの認証で要求を送ることと、その認証情報を集めて保存することは認められていない。
- `claude setup-token`のトークンは、CIやスクリプトでの利用が文書にある（有効期間は1年）。一方、プランの使用量の上限は「通常の個人の利用」を前提にしている。**自分のサーバーで常時動かしてよいかを、直接書いた文は見つからなかった。**

このため、次のとおりにする。

- サブスクリプションの認証は、開発者が**自分のアカウントを、自分の環境で、自分の仕事に**使う場合に限る。ほかの人の課題を受ける環境では、`ANTHROPIC_API_KEY`にする。
- 配布するイメージに`claude`を入れない。自己開発用のイメージを別に作る。テンプレートのパラメーターにも出さない。
- 常時の自動起動（Phase 10）をサブスクリプションで動かす前に、規約を読み直す。はっきりしなければAPIキーにする。

### 10.8 AIのレビュー（2026-12-27。2026-12-28に実装）

検査（10.2）に通った後、PRを出す前に行う。設定ファイルの`review`で止められる。

- **書いたエージェントとは別の、新しい会話で行う。** 渡すのは、課題、元のcommitからの差分の全体、人が書いた指示（11.6）である。書いた側の説明は渡さない。
- 道具は、リポジトリを読むものだけにする。コマンドの実行と書き込みはさせない。
- モデルは別に指定できる（`REVIEW_MODEL`。無ければ同じモデル）。
- 結果は、重大さ、場所、内容の決まった形で受け取る。形が崩れていたら「レビューできなかった」とし、合格にしない。
- 重大な指摘は、エージェントに返して直させる。直したら、検査とレビューをやり直す。回数に上限を付け、仕事のステップ数とトークン数の上限に含める。
- 残った指摘は、モデルの文の加工（5章）をしてPRに書く。
- 結果は、見たcommitのSHAと一緒に残す。**その後にcommitが足されたら、結果は無効とし、見直す。**

**差分に混ぜた指示にだまされることや、見落としがある。** 誤りを減らすためのもので、安全の境界にはしない。

実装で決めたこと（2026-12-28）:

- **検査の後、`finish`の中で行う**（10.2と同じ場所）。CIの修正と、人の修正の依頼への対応でも通る。毎回、元のcommitからの差分の全体を見る。
- **読むのはApplicationのgitから、SHAを固定して行う。** 道具は`read_diff`、`read_file`、`search`、`list_files`、`submit_review`。Workspaceは使わないので、リポジトリのコードが読む内容を変えられない。パスは名前のまま扱い、リンクはたどらない。
- **両方のエンジンで同じ道具の組を使う。** `claude`では、レビュー役のプロセスが、返事を待っている書き手のプロセスと同時に動く。
- 重大さは`critical`、`major`、`minor`の3つで、`critical`と`major`を直させる。セキュリティの後退とデータの損失は`critical`で、失敗の時だけ起きるものも含むと、レビュー役に伝える。評価で、部外者に情報が漏れる誤りを`minor`にした例があったためである。返すのは2回まで（検査の`maxFixAttempts`とは別に数える）。
- 返した後に中身が変わっていなければ、見直さずに、前の指摘を付けて出す。指摘が誤っている場合の出口である。
- **指摘を返しても、検査に通った変更は失わない**（レビューで再現して直した）。直す前の結果を持っておき、直しが上限や検査の失敗で終わったら、それを指摘と一緒に出す。LLMの停止と認証の失敗、取り消しの場合は出さない。残りが少ない時（3ステップ未満、またはそのレビューの2倍未満のトークン）は、初めから返さない。
- レビューは、書き手の時間の上限より少し前（残りの1割、最大1分）に打ち切る。
- **上限まで指摘が残っても、pull requestは出す。** 本文に指摘を書く。検査の失敗とは扱いが違う。自動マージ（10.9）の条件は満たさない。
- 上限に達した、形の崩れた結果しか出ない、などでは「レビューできなかった」と理由の名前を本文に書く。LLMの停止と認証の失敗は、実行の失敗として扱う（12.2）。
- 結果は、公開の記録（`publication`）の中に、見たcommitのSHAと一緒に、pushの前に保存する。pushの前後で落ちても失われない。
- 使用量は、仕事と1日のトークン数に数える。書き手の残りもその分だけ減る。

### 10.9 自動マージ（2026-12-27。2026-12-28に実装）

次の条件をすべて満たすPRだけを、自動でマージする。1つでも欠ければ残し、理由を人に知らせる。

1. 設定ファイルに`merge: auto`がある。無ければ`manual`とする。このファイルはエージェントが変えられないので、人が一度だけ決めることになる。
2. 設定ファイルの検査が1つ以上動き、すべて通っている。
3. GitHubのRulesetで、マージに必須の検査（required status checks）が決まっていて、通っている。
4. AIのレビューに、重大な指摘が残っていない。
5. 変更の大きさが、自動マージ用の上限に収まっている。作り直して一致した生成ファイル（10.3の`generated`）は数えない。
6. マージ先と競合していない。
7. 計画役が始めた仕事ではない（11.12）。

**マージの方法（2026-12-28、利用者の決定で変更）:** Draftを外し、**アプリがマージAPIを、検査したcommitのSHAを指定して呼ぶ。** GitHubの自動マージ（auto-merge）は使わない。auto-mergeが解除されるのは、書き込み権限のない人がpushした時などで（[GitHubの文書](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/automatically-merging-a-pull-request)）、書き込み権限のある人が判定の後に足したcommitは、そのままマージされるためである。3はGitHubが守る。**1、2、4、5はアプリだけの判断で、GitHubは強制しない。**

**`merge: auto`にしてはいけないリポジトリ:**

- マージすると、そのまま本番に出る。この場合、マージがデプロイの承認を兼ねるので、人が行う。
- mainへのpushで動くCIが、承認なしでシークレットを使う。今は`agent/*`のブランチをシークレットから離せばよい（README）が、自動マージでは、人が見ていないコードがmainのCIで動く。シークレットはGitHubのEnvironmentに置き、人の承認を必須にする。

アプリはこの2つを見分けられないので、READMEに書き、既定を`manual`にする。

**実際のGitHubで確かめたこと（2026-12-28、公開の個人リポジトリ、GitHub App）:**

- 権限は、今の`Contents: Read and write`と`Pull requests: Read and write`で足りる。Draftの解除もできた。
- mainのRuleset（PRと必須の検査）で、Appのマージは、Draft、検査が未完了、検査が失敗の時に`405`で拒否された。古いSHAは`409`、mainの直接の更新は`422`だった。通った後はマージできた。
- 必須の検査は`GET /rules/branches/<branch>`で、アプリが避けられるかは`GET /rulesets/<id>`の`current_user_can_bypass`（Appは`never`）で分かる。
- 今までREADMEで勧めていた「`agent/*`以外の更新を禁じる」Rulesetは、mainのマージも禁じる。自動マージでは、mainを別のRulesetにする。

**実装で決めたこと（2026-12-28）:**

- **判定する場所は、PRのCIの結果が分かった実行である。** そのため、Actionsが動かないPRはマージしない。条件は1か所で判定する。
- 2と4は、commitを作った時に判定して、公開の記録に残す。表示用に加工する前の指摘を使う。
- `merge: auto`は、マージする時の既定のブランチから読む。持ち主が途中で`manual`に戻せば効く。
- 5の上限は、20ファイル、500行。本文を読めないファイル（バイナリなど）があればマージしない。
- 修正の依頼は、対応済みのものも、承認されるまで残っているとみなす。
- **mainの先端のCIが失敗している、または終わっていない間は、マージしない。** マージの後の失敗が、どの変更のせいかを分けるためである。
- Draftの解除とマージは、別の回に行う。解除で新しいCIが動くことがある。解除の後にマージしないと決めたら、Draftに戻す。
- 「計算中」と`clean`以外の状態は、pushから2時間まで待つ。
- 条件を調べられない（権限が無いなど、やり直しても変わらない）場合は、`blocked`として人に任せる。仕事は失敗にしない。
- マージする前に、そのことを保存する。応答を失っても、次に見た時に自分のマージと分かる。

**レビューを受けて足したこと（2026-12-28、`security-reviewer`の指摘）:**

- **テストのファイル（`testPaths`）を消したか、名前を変えたPRは、人に残す**（利用者の決定）。テストの中身を弱める変更は止まらない。
- レビュー役に差分の全体を見せられなかったPR（48KiBを超える、テキストでない）は、人に残す。レビュー役の道具は長い行の途中で切るので、指摘が無くても、見たとは言えない。
- アプリがDraftを外した後に人がDraftに戻したら、外し直さない。
- アプリが自分のマージとみなすのは、`merged_by`が自分の時だけ。PATでは、同じアカウントの人のマージと区別できない。
- mainのCIは、mainへのpushで始まったものだけを数える。戻すのは、落ちたworkflowが直前のcommitで通っていた時だけ。
- マージにだけ要る権限が無い（403）か、やり直しても変わらない拒否は、そのPRを人に残す。アプリは止めない。

**Kindで確かめたこと（2026-12-28）:** アプリによるマージ、大きさの上限で残すこと、mainのCIが落ちて戻すPRを作り自動マージを止めること、`POST /resume`での再開。ほかの条件と、停止の知らせは、テストだけで確かめた。

**残っている限界:**

- マージの応答を失い、その後に仕事が取り消しや回数の上限で終わると、そのマージのCIは見ない。
- 必須の検査がAppに固定されていない（`integration_id`が無い）と、同じ名前のstatusで満たせる可能性がある（未確認）。
- CIが何も始まっていないかの猶予は、pushの時刻ではなくcommitの時刻から数える。

**マージの後:**

- 仕事はマージした所で`succeeded`で終える（依存する仕事は始まる）。マージcommitのCIは、実行と別に見る。
- **戻すのは、直前のcommitでCIが通り、マージcommitで落ちた時だけ。** 直前から落ちていれば何もしない。直前の結果が無い、CIが始まらない、終わらない、読めない場合は、戻さずに自動マージを止める。
- 戻すcommitはアプリのgitで作り、`agent/revert-<仕事ID>`にpushして、DraftのPRを出す。同じファイルが後で変わっていたら、行単位では合わせず、人に任せる。GitHubの`revertPullRequest`は、`agent/`の外にブランチを作るので使わない。
- 同じ変更は1回だけ戻す。戻すPRは自動マージしない。
- 自動マージの停止は、新しい仕事の停止とは別に持つ。`POST /resume`で、両方を再開する。
- マージの理由と、戻したことは、結果のコメントと知らせで伝える。割合と件数は`GET /status`に出す。「手直しなし」は、修正の依頼がなく、人がcommitを足していないことを言う。人の手直しを見るのは、アプリが仕事のPRを見ている間だけである。

### 10.10 アプリに同梱するSkill（2026-12-27、未実装）

オーケストレータのAIに、仕事の進め方をSkill（`SKILL.md`の形式）で渡す。**アプリの一部として同梱する汎用のもの**で、どの言語、どのリポジトリでも使える内容にする。特定のリポジトリのコマンドや規約は書かない。それは対象リポジトリの`instructions`（11.6）に置く。

| Skill | 内容 | 渡す時 |
|---|---|---|
| `implement-change` | 調べる、最小の変更をする、確かめる、の進め方 | 実装を始める時 |
| `fix-failing-check` | 失敗の再現、原因の特定、直し方。テストを弱めて通さない | 検査かActionsが落ちた時 |
| `address-review` | 指摘の確かめ方と直し方。誤った指摘への答え方 | AIか人の指摘を直す時 |
| `review-change` | 見る観点、重大さの決め方、根拠の示し方 | レビュー役（10.8） |
| `plan-work` | 目標と課題の分け方、依存関係と優先度の付け方、完了の条件の書き方、始めない項目の見分け方 | 計画役（11.12、11.13） |
| `write-tests` | 何をテストするか、既存の書き方への合わせ方 | モデルが必要とした時 |
| `ask-human` | 聞くか自分で決めるかの分け方、質問の書き方 | モデルが必要とした時 |

**渡し方:**

- 役割と起きた理由で決まるものは、**アプリが選んで最初に渡す。** モデルが読み忘れることを防ぐ。
- それ以外は、名前と説明だけを渡し、モデルが`read_skill`の道具で本文を読む。レビュー役と計画役にも、その役割に要るものだけを見せる。
- `AGENT_ENGINE`のどちらでも、同じ方法で渡す。`claude`のSkill機能は使わない（10.7で止めている）。OpenAI互換のLLMでも同じ内容が使える。

**置き場所:** `apps/agent-orchestrator/skills/<名前>/SKILL.md`。ビルド時にプログラムに埋め込む。Workspaceからは書き換えられず、版はイメージと一緒に決まる。Skillにスクリプトは付けない。

**守ること:**

- **安全の決まりをSkillだけに書かない。** モデルが読まないことも、従わないこともある。守らせることは、コードで検査する。役割と、入力を信用しない指示は、今と同じく常に渡すシステムプロンプトに置く。
- Skillは短く保つ。1つの大きさに上限を付け、テストで確かめる。
- 使ったSkillの名前とアプリの版を、実行の記録に残す。変更の良し悪しを比べるためである。
- 変えた時は、決まった評価課題で前の版と比べる（Phase 12）。

最初は同梱のものだけにする。利用者が足す、置き換える仕組みは、必要になってから決める。自己開発では、Skillは自分への指示なので「自分を縛る部分」とし、`protectedPaths`に入れて人が変える。

### 10.11 対象リポジトリのAI向けの設定の扱い（2026-12-27。書き換えの拒否と、`AGENTS.md`／`CLAUDE.md`、`instructions`の読み込みを実装。Skillは未実装）

対象リポジトリには、Claude Codeなど、ほかのAIツールのための設定があることが多い。**文章は読む。実行されるものは動かさない。どちらもエージェントに書き換えさせない。**

| 対象リポジトリにあるもの | 扱い |
|---|---|
| `AGENTS.md`、`CLAUDE.md` | 読んで、毎回渡す。`instructions`の指定が無ければ、一番上の`AGENTS.md`、無ければ`CLAUDE.md`を使う。下の階層のものは、場所だけを伝え、元のcommitから`git show`で読ませる（作業中のファイルは書き換えられうる） |
| リポジトリのSkill（`.claude/skills/`など） | `skills`に名前を挙げたものだけを、`read_skill`（10.10）で読めるようにする。手元のPCでの作業が前提のものが多いので、自動では使わない |
| フック、権限の設定（`.claude/settings.json`など） | 動かさない。資格情報を持つApplicationの側で、任意のコマンドが動いてしまう |
| MCPの設定（`.mcp.json`など） | つながない。通信と資格情報が要り、隔離が崩れる |
| サブエージェント、独自コマンド | 使わない。役割の分担はアプリが決める |

- どれも、仕事の元のcommitから読む（11.2）。大きさに上限を付け、超えたら切り詰めずに失敗にする。
- `CLAUDE.md`の`@ファイル名`の取り込みは、リポジトリの中のファイルに限り、1段だけたどる。リンクはたどらない。`AGENTS.md`がリンクなら`CLAUDE.md`を読む。取り込みも含めて64KiBまで。
- フックで守っていた決まりは引き継がれない。必要なものは、`checks`か`protectedPaths`に書き直す（READMEに書く）。

**食い違った時の優先順位**は、上から次のとおり。

1. アプリのコードによる検査と、システムプロンプトの安全の決まり
2. `.agent-orchestrator.yaml`
3. リポジトリの指示（`instructions`）と、リポジトリのSkill
4. 同梱のSkill（10.10）

システムプロンプトは、ファイルの中の指示に従わないように伝え、アプリが元のcommitから読んで渡した指示だけを例外にする。課題の本文、コード、コマンドの出力は、今と同じくデータとして扱う。

**書き換えの拒否（2026-12-27に実装）:** 次に当たる追加、変更、削除、名前の変更を、設定が無くても常に拒否する。大文字と小文字は区別しない。

- エージェントに渡した指示のファイル: `instructions`に挙げたものと、渡した一番上の`CLAUDE.md`が`@ファイル名`で取り込んでいるもの。`CLAUDE.md`を渡していなければ、取り込み先は対象にならない（`protectedPaths`に書く）
- どの階層でも: `AGENTS.md`、`AGENTS.override.md`、`CLAUDE.md`、`CLAUDE.local.md`、`GEMINI.md`、`.claude/`、`.agents/`、`.codex/`、`.gemini/`、`.cursor/`、`.cursorrules`、`.mcp.json`

拒否する理由の例: `.claude/settings.json`にフックを足す変更がマージされると、そのリポジトリを手元で開いた開発者のPCでコマンドが動くおそれがある。ツールは増えるので、この一覧だけでは守り切れない。`.vscode/`や`.husky/`など、手元で実行されるほかのファイルは`protectedPaths`に書くことを、READMEで勧める。

変えたほうがよい時は、エージェントが提案をPRの本文に書き、人が変える。

## 11. 常時稼働の構成（2026-12-27。11.2〜11.4、11.7と、11.6の`instructions`と、11.13の優先度と依存関係と、11.5のうち定期実行のほか、11.8を実装。定期実行は2026-12-28に実装。ほかは提案）

Anthropicの記事[Building always-on agents](https://claude.com/ja/resources/articles/building-always-on-agents)（2026-11-13公開、2026-12-27に確認）を手本にする。記事の要点は次のとおり。

- 常時稼働のエージェントは、ずっと動いているわけではない。**短い実行と、長い休止の繰り返し**である。
- 違いは、エージェントのループの外側にある。必要な部品は、受信箱（event inbox）、タイマー、記憶、権限、送信箱（outbox）の5つである。

最小版のアプリは、1回のリクエストで1回の実行をして終わっていた。ループ（`internal/agent`）は変えずに、外側に5つの部品を足す。10章の検査は記事が扱っていない部分なので、そのまま残す。

### 11.1 記事との対応

| 部品 | 今 | 足すもの |
|---|---|---|
| 受信箱 | `POST /works`。保存して受け付け、順に処理する（11.4。実装済み） | GitHubからのイベント（11.9） |
| タイマー | 質問の回答の期限（11.7） | CIの結果を確かめる期限と、定期実行（11.5） |
| 記憶 | 仕事の状態、使用量、元のcommit、出したPRをDatabaseに持つ | 人が書いた指示、仕事ごとの進み具合、報告済みの記録（11.6） |
| 権限 | 資格情報はApplicationだけが持つ。危険な変更は拒否する | なし（人への質問は実装済み。11.7） |
| 送信箱 | DraftのPR。やり直しても1つ | issueへの報告（11.8） |

採らないもの:

| 記事にあるもの | 理由 |
|---|---|
| Claude Managed Agents | 利用者が選んだLLMを、利用者のキーで呼ぶ方針（10.1）と合わない |
| 資格情報を付けるプロキシ | 目的は達成済み。Workspaceに資格情報も通信もない（5章） |
| 危険な操作を見分ける分類器 | モデルの道具は5つだけで、`ask_human`のほかはWorkspaceの外に影響しない。外に出る操作はコードで検査する |
| 過去の会話から記憶を自動で整理する（dreaming） | 11.6の理由で、モデルが書く長期の記憶を持たない |
| 複数のエージェント | 記事も1体から始めることを勧めている |

### 11.2 仕事と実行を分ける

今は、1つのIDが実行、ブランチ、PRを兼ねている。休止して再開するには、これを分ける。

- **仕事（work）:** 課題1件。ブランチ`agent/<仕事ID>`とPRを、それぞれ最大1つ持つ。
- **実行（run）:** 仕事を進めるために1回起きること。イベントを受け取り、作業し、結果を保存して終わる。TaskとWorkspaceは実行ごとに作り、終わりに消す。

仕事の状態は次のとおり。

| 状態 | 意味 | 次に進むきっかけ |
|---|---|---|
| `queued` | 順番待ち | 実行の空き |
| `running` | 実行中 | 実行の終わり |
| `waiting` | 休止中。理由は`ci`、`review`、`human`、`llm_limit`（10.7）、`external`（12.2）、`dependency`と`children`（11.13） | タイマー、人の回答と指摘、ほかの仕事の終わり |
| `succeeded`／`failed`／`canceled` | 終わり | なし |

- `canceled`は、人が取り消した時と、人がPRをマージせずに閉じた時の状態である。取り消しの口を足し、実行中なら止めて片付ける。
- PRを出してCIが通っても、マージされるか閉じられるまでは`waiting`（`review`）とし（Phase 10。それまでは、CIの結果が出たら終わる）、人の指摘を待つ（11.9）。期限が来たら、PRを残して`succeeded`で終わる。
- `waiting`の間にPRがマージされたら`succeeded`で終わる。**閉じられたPRを開き直したり、作り直したりしない。**
- **元にするcommitは、仕事の最初の実行で決めて、終わりまで変えない。** 設定、指示、差分の検査は、すべてこのcommitを基準にする。待つ間にマージ先が進んでも、途中で条件が変わらない。競合は人が解く。

`waiting`の間は、WorkspaceもLLMも使わない。ほかの仕事を進められる。

上限は3段にする。

| 単位 | 上限 |
|---|---|
| 実行 | 経過時間（今の`AGENT_MAX_DURATION`） |
| 仕事 | 全実行を合わせたステップ数とトークン数（今の`AGENT_MAX_STEPS`と`AGENT_MAX_TOKENS`）、実行の回数、`waiting`の期限 |
| 1日 | 始める仕事の件数とトークン数 |

ステップ数とトークン数は仕事の単位で数える。実行ごとに数え直すと、起きるたびに上限が戻る。

### 11.3 構成と保存先

```
人のリクエスト ─┐
GitHubの確認 ───┼▶ 受信箱 ─▶ ワーカー（既定は1件）─▶ Workspace
タイマー ───────┘   ▲            │
                    │            ├─▶ 仕事の状態と記憶
                    └─ 期限 ◀────┤
                                 └─▶ 送信箱 ─▶ GitHub（PR、コメント）
```

受け口、ワーカー、タイマーの確認、送信は、1つのApplicationの中で動かす。Applicationのレプリカは最小1で、0には縮まないため（`min_replicas`）、起こす仕組みは別に要らない。

保存先は、同じEnvironmentの**Database（Postgres、`db.nano`）**にする（2026-12-27、利用者の決定）。マニフェストで宣言でき、接続情報はConfigの`databaseRefs`で渡せる（2026-12-27、Kindで確認）。

| 案 | 採らない理由 |
|---|---|
| RWXのVolumeにSQLite | NFSの上ではファイルのロックに頼れない。このVolumeでは`.nfs*`の問題も出ている（9章） |
| VolumeにJSONのファイル | イベントの取り出しと重複の排除を自作することになる |
| KVStore | 状態の移り変わりと送信の記録を、1つのトランザクションで書きたい |

MinervaのPub/SubとJobは、最初は使わない。

| サービス | 使わない理由 | 使う場面 |
|---|---|---|
| Pub/Sub | 重複の排除、順番、取り消しのために、結局Databaseにも状態が要る。状態の保存とメッセージの送信を1つのトランザクションにできない | GitHubのイベントをプラットフォームが受けて配る時（7章）。ワーカーを別のApplicationに分けて増やす時 |
| Job（定期実行を含む） | 本体が常に動くので、起こす役が要らない。決まった時刻の繰り返し用で、仕事ごとの期限には向かない。Build済みのイメージを動かすものなので、任意のcommitの検査にはWorkspaceが合う | 評価課題の一括実行など、終わりのある重い処理を分ける時 |

受信箱の入口は1か所にまとめ、後からPub/Subを足しても、ワーカーを変えずに済むようにする。

今のテーブルは、`works`、`runs`、`events`、`places`（実行が作ったTaskとWorkspace）、`days`（日ごとの集計）、`control`（停止の状態と、続けて失敗した数）、`questions`（質問と回答）、`timers`（後で起きること）、`deliveries`（issueへのコメント。11.8）、`notices`（12.4）、`marks`（11.9）などである。pushするcommitとPRの記録は`works`に持つ（11.8）。Databaseが要る分、導入の手間と費用が増える。テンプレートに含めて、利用者の手作業は増やさない。

### 11.4 受信箱とワーカー

- 受け口は、イベントを1行保存して、すぐに仕事のIDを返す。`409`は無くし、代わりに待ちの件数に上限を付ける（12.1）。重い検査は実行の中で行う。
- イベントには重複を防ぐキーを付ける。同じキーは1回だけ保存する。
- ワーカーは、期限付きで仕事を1件取り、動いている間は期限を延ばす。アプリが落ちたら、期限が切れた後に別のワーカーが取り直す。
- **取り直しは、最後に保存したcommitからやり直す**（pushの前後で落ちた場合は11.8）。 途中の会話は復元しない。やり直しにも費用がかかるので、回数に上限を付け、超えたら`failed`にする。
- 同じ仕事に届いた複数のイベントは、1回の実行にまとめる。
- 同時に動かす数の既定は1件である（増やせる。12.1）。Volumeを使うApplicationの更新では、古いPodを止めてから新しいPodを作る（`Recreate`。コードで確認）。それでもノードの障害では2つ動きうるので、メモリの印ではなくDatabaseの期限で守る。期限を失ったワーカーは、pushもコメントもしない。

実装で決めたこと（2026-12-27）:

- **同時に動かす数は、Databaseで守る。** 仕事を取る時に、制御の行のロックの中で実行中の数を数える。`running`の実行は、仕事ごとに1行に限る一意インデックスを置き、同じ仕事を2つ動かさない（2026-12-30、[ADR-0190](../adr/0190-agent-orchestrator-may-run-several-works-at-once.md)）。
- 期限はDatabaseの時計で判断する。pushの直前と、PRを作る直前に、期限を延ばせることを確かめる。確かめてからpushが終わるまでに期限が切れる隙間は残るが、ブランチが既にあればpushは拒否されるので、上書きは起きない。
- 実行の回数は、取った時に数える。更新で止められた時と、外部の停止で待つ時は、数えない。
- 落ちた実行が残したTaskとWorkspaceは、次の実行の前に消す。残っていると、Quotaが足りずに再開できないことがある。
- 元のcommitは、マージ先のブランチから消えていても使えるようにする。Volumeを作り直した場合は、GitHubからcommitを直接取る。

### 11.5 タイマー

- **後で確かめる期限（follow-up）:** 実行の終わりに設定する。最初の用途は、PRを出した後のActionsの結果の確認である。**結果を待ち続けず、実行を終えて`waiting`にする。** 期限が来たらアプリがGitHubに問い合わせ、まだ終わっていなければタイマーを掛け直す。LLMを呼ぶのは、失敗を直す時だけである。
- **定期実行（schedule）:** 人が決めた課題を、決まった時刻に仕事にする。課題文と時刻は`.agent-orchestrator.yaml`に書き、マージ先のcommitから読む。前回の仕事が終わっていなければ、その回は飛ばす。

実装で決めたこと（2026-12-27、CIの結果の確認）:

- **確認は、短い実行として行う。** 期限（`not_before`）が来た仕事をワーカーが取り直し、WorkspaceとLLMを使う前にGitHubに聞く。まだなら、期限を掛け直して終わる。取り直しの仕組み（11.4）がそのまま効くので、落ちても失われず、同じ期限で2回起きない。`timers`の表は、質問の回答の期限だけに使う。
- この実行は、落ちた回数にも、外部の停止の回数にも数えない。
- **実行中のCIを待つ6時間は、pushと実行の開始（`run_started_at`）の遅い方から数える（2026-12-29）。** 質問の回答を待つ、翌日に回すなどで、pushから時間がたった後に人が再実行することがある。実行中のものが複数あれば、最後に始まったものから数える。開始の時刻は毎回GitHubから読み、保存しない。
- **ログは保存しない。** 直す実行が毎回読み直す。
- 結果が出たら仕事を終える。`waiting`（`review`）で人の指摘を待つのは、Phase 10で足す（11.9）。
- 1つの仕事で足す修正は最大2回とする。直しても落ちるか、エージェントが変更なしで終えたら、PRを残して失敗にする（`ci_failed`）。
- **ジョブのステップが1つも無い失敗は、コードの失敗とみなさない。** 支払いの失敗でジョブが始まらない時も、GitHubは結論を`failure`と返す（実際のリポジトリで確認）。LLMには渡さず、`not_run`とする。
- 同じワークフローとイベントの実行が複数あれば、失敗を優先し、無ければ新しいものを見る。PRの説明やラベルを変えただけで、落ちた検査を飛ばす実行が新しくできることがあるためである（レビューで再現）。
- **続きの起点は、pushの前に、公開の記録と同時に保存する。** pushの後に障害が起きると、次の実行が古い内容から始まり、PRに出した変更を消すおそれがあった（レビューで再現し、直した）。直す時は、元のcommitからは決して始めない。
- Actionsの権限が無い時は、新しい仕事を止めずに`unreadable`で終える。PRは出せているためである。

定期実行は、期限が来たら受信箱にイベントを入れるだけにする。止まっていた間に過ぎた分は、まとめて1回だけ行う。

実装で決めたこと（2026-12-28、定期実行）:

- 時刻は、UTCの`HH:MM`と曜日だけで書く。cronの書き方は、読み違えやすいので使わない。
- **前回のPRが開いたままの時も飛ばす。** 仕事はPRを出してCIが通れば終わるので、仕事だけを見ると、マージされるまで毎回同じ変更のPRを作ってしまう。
- **変更が無ければ成功にする。** 失敗にすると、直す所の無い日が3回続いただけで、新しい仕事が全部止まる。エージェントにも、変更なしで終えてよいと伝える。
- 予定ごとに「最後に扱った回」だけをDatabaseに保存する。仕事の追加と同じトランザクションで進めるので、落ちても失われず、2回始まらない。順番待ちが満杯なら進めず、次に見た時に始める。
- 新しい予定と、時刻を変えた予定は、過ぎた回を扱い済みにする。書いた直後に始まると驚くためである。
- 仕事のIDは、予定の名前と回から決める。Databaseを古い状態に戻しても、同じブランチとPRが見つかる。
- 設定ファイルは、GitHubのAPIで既定のブランチから読む。読めない時は何も変えない。

### 11.6 記憶

| 種類 | 置き場所 | 書く人 |
|---|---|---|
| 指示（規約、作業の進め方） | 対象リポジトリのファイル。`.agent-orchestrator.yaml`の`instructions`で指定し、マージ先のcommitから読む。既定は`AGENTS.md`（10.11） | 人 |
| 進み具合（済んだこと、残り、検査の結果、質問と回答） | Database。仕事ごと | アプリとモデル |
| 報告済みの記録 | Database（`deliveries`） | アプリ |
| 利用者の好みなど、仕事をまたぐメモ | **持たない** | なし |

- `instructions`に指定したファイルは、`protectedPaths`と同じく、エージェントの変更を拒否する。大きさに上限を付ける（2026-12-27に実装。書き方は10.3）。
- **モデルが書いたメモを、別の仕事に自動で渡さない。** 課題とリポジトリの中身は信用できない入力なので、混ぜられた指示が記憶に残り、後の仕事にも効いてしまう。残したい知識は、人が指示のファイルに書く。
- 進み具合は、その仕事の次の実行にだけ渡す。モデルが書いた部分は信用できない入力として扱い、大きさに上限を付ける。
- GitHubを見れば分かることは写さず、番号だけを持つ。
- `tasks/<task_id>/`はWorkspaceが書けるので、記憶を置かない。

**再開のしかた:** 記事は保存したセッションを再開するが、ここでは**新しい会話で始める**。Workspaceは休止中に消えており、古い会話が指すファイルやプロセスはもう無いためである。長い会話を送り直す費用もかからない。渡すものは次の4つとする。

1. 課題と指示
2. 進み具合
3. 起きた理由（失敗した検査のログ、人の回答など）
4. 作業の続きのcommit

4のために、実行の終わりにbundleを取り込み、差分を検査した上で、Applicationだけが書ける場所に保存する。**検査するのは、元のcommitからの差分の全体とする。** 足した分だけを見ると、実行のたびに少しずつ上限を超えられる。次のWorkspaceへの渡し方は、10.6の「検査用のWorkspaceへのcommitの渡し方」と同じ仕組みにする。

会話の全文は、調査のためにも既定では保存しない。

### 11.7 権限と、人への質問

| 扱い | 操作 |
|---|---|
| 自動で行う | Workspaceの中の作業、検査、自分の仕事のブランチへのpush、PR、その仕事のissueとPRへのコメント、条件を満たすPRのマージ（10.9） |
| 拒否する | `.github/`、`.agent-orchestrator.yaml`、AIツールの設定ファイル（10.11）、`protectedPaths`、`instructions`のファイルの変更、ほかのブランチへのpush（5章、10.3） |
| 人に聞いて待つ | 決め方で結果が大きく変わること。小さな点は自分で決め、判断をPRに書く |
| 人だけが行う | デプロイの承認、条件を満たさないPRのマージ、上限と権限の変更 |

モデルの道具に`ask_human`を1つ足す。呼ばれたら、次のとおりにする。

1. 作業の続きと進み具合を保存する。
2. 質問を仕事に保存する。人は`GET`で読み、APIで答える。issueから始めた仕事では、issueにもコメントする（11.9の権限が要る）。
3. 実行を終え、Workspaceを消し、仕事を`waiting`（`human`）にする。
4. 回答がイベントとして届いたら、新しい実行で続ける。期限までに来なければ`failed`にする。

質問と承認の場所は次のとおり。人が見る場所を増やさないため、専用の画面は作らない。

| 内容 | 場所 |
|---|---|
| 質問（issueから始めた仕事） | そのissueのコメント。人は返信で答える |
| 質問（APIから始めた仕事） | `GET`で読み、APIで答える |
| 修正の依頼、自動マージにならないPRの確認とマージ | GitHubのPR |
| デプロイの承認 | このアプリの外。対象のリポジトリのデプロイの仕組みで行う（GitHubのEnvironmentの承認、MinervaのReleaseの切り替えなど） |

GitHubの通知がそのまま人への知らせになる。ただし、アプリが本人のPATを使うと、本人の操作とみなされて通知が届かないおそれがある（未確認）。GitHub Appを使う（6章、README）。Appのコメントは通知が届いた（2026-12-28）。

**回答では、拒否する操作を許可できない。** 回答はモデルへの入力になるだけで、コードの検査は変わらない。質問の回数には上限を付ける。

実装で決めたこと（2026-12-27）:

- **作業の続きは、Volumeの`works/<仕事ID>/<commit>.bundle`に置く。** Workspaceがマウントするのは`shared/`と`tasks/<task_id>/`だけなので、ここは見えない。ファイルを書いた後に、commitのIDを質問と同じトランザクションでDatabaseに書く。Volumeが作り直されて無くなっていれば、元のcommitからやり直し、そのことをモデルに伝える。
- 質問の時も、元のcommitからの差分の全体を検査する。拒否する変更があれば、質問を受け付けず、戻してから聞き直させる。検査（10.2）は流さない。
- モデルが書いた質問とメモは、次の会話では各行に`> `を付けて渡す。回答のふりをさせないためである。
- 前の変更が消えた状態で質問したら、1度だけ聞き返す。調べるために変更を脇に置いたままのことがあるためである。
- 質問は1つの仕事で3回まで。上限に達したら道具を渡さず、自分で決めて要約に書かせる。ステップ数かトークン数が残っていない時は受け付けない。答えても続けられないためである。
- 回答では質問の番号を指定する。再送された回答が、次の質問への回答になるのを防ぐ。
- 回答を待つ仕事は、待ちの件数の上限に数えない。数えると、答えがない質問だけで、最長7日、新しい仕事を受けられなくなる。質問で終わった実行は、落ちた回数にも数えない。
- 期限切れの失敗（`no_answer`）は、「3件続けて失敗」に数えない。アプリの異常を示すものではない。
- タイマーは、期限が来たら、行を消すこと、イベントの記録、状態の変更を1つのトランザクションで行う。11.5では「受信箱にイベントを入れるだけ」としたが、回答の期限切れは実行を起こさないので、その場で終わらせる。
- 直させる回数（`maxFixAttempts`）は実行ごとに数える。質問で最大3回数え直しになるが、ステップ数とトークン数の上限は仕事全体で効く。

### 11.8 送信箱

送るものは4種類に絞る。PRまたは失敗の報告、質問、自動マージできない理由、待ちの期限切れである。途中経過は送らず、`GET`で見られるようにする。APIから始めた仕事にはissueが無いので、コメントは送らず、`GET`とPRだけで伝える。

- 送る内容は、仕事の状態と同じトランザクションで`deliveries`に保存し、その後に送る。
- **pushとPRの作成は、やり直しても1つになるようにする。** 今は、pushの後にPRの作成で失敗すると、ブランチだけが残る。次のようにする。
  - ブランチ名は仕事IDで決める。pushの前に、pushするcommitのSHA、タイトル、要約を保存する。
  - 落ちた後は、先にブランチを見る。先頭が保存したSHAなら、エージェントを動かさず、PRの確認に進む。ブランチが無い、または前回のpushのままなら、保存したcommitをpushし直す（手元に無ければ実行をやり直す）。どれでもなければ止める。
  - **この確認は、毎回の実行の最初に、Databaseの記録にかかわらず行う**（実装済み）。Databaseをバックアップから復元した後も、同じ確認で二重を防げる。閉じられたPRが見つかれば`canceled`にする。
  - 保存するのは、SHAだけでなくPRに書く内容の全体とする。検査の結果が無いと、作り直したPRに「検査なし」と誤って書くことになる。
  - PRを作る前に、そのブランチのPRを探す（`GET /repos/<owner>/<repo>/pulls?head=<owner>:<branch>&state=all`）。
- コメントには仕事と送信のIDを見えない形で入れる。結果が分からないまま失敗したら、送り直す前にIDで探す。
- 同じPRへの追加は、強制pushをせず、commitを足す。ブランチの先頭が、保存してあるどのSHAとも違えば、人が足したとみなして止める（10.4）。
- モデルが書いた文には、PRと同じ加工（5章）をする。

実装で決めたこと（2026-12-28、issueへの報告と質問）:

- **書くのは、質問と、`succeeded`か`failed`で終わった結果だけとする。** 人がしたこと（取り消し、マージ）は書かない。PRを出した時も書かない。PRの`Closes #<番号>`で、issueの画面に出るためである。
- 結果は決まった文と、失敗の種類、PRのURL、仕事のIDだけにする。失敗の理由の文は、課題文やコマンドの出力が混ざりうるので入れない。モデルの文は質問だけで、コードブロックに入れる。
- **渡す前に、渡したことを保存する。** コメントの直後に落ちても、次は「前に試した」と分かり、IDで探してから書く。次に渡すまでの間隔（2分から始めて最大64分）は1回の送信の上限より長いので、アプリが2つ動いても同時には書かない。50回（約2日）であきらめる。
- IDは乱数にする。仕事のIDから作ると、外部の人が先に同じ印を書いて、報告を止められる。
- 送る前に回答か取り消しがあった質問は、送らない。
- 次の実行の直前に送る。実行は1時間かかりうるためである。
- **返信は、質問のコメントより後の、書き込み権限のある人のコメントとする。** その時までの分を1つの回答にまとめる。先に書いた人だけを一覧で調べ、権限のある人の本文だけを取る。外部の人が長いコメントを並べても、回答が読めなくならないためである。
- アプリ自身のコメントは、見えない印で見分けて除く。11.9では「コメントのIDで見分ける」としたが、応答を失ったコメントのIDは分からないためである。
- レビューで直した点（2026-12-28）:
  - 期限が過ぎても、その後に返信を1回読むまでは時間切れにしない。実行中や障害の間に書かれた回答が失われ、「誰も答えなかった」と書くことになるためである。読めないままなら、期限の1日後に終える。
  - 書き込み権限のないアカウントは30分覚えておく。覚えないと、外部の多数のアカウントのコメントで、トークンの問い合わせの上限を使い切られる。
  - 前に試したコメントを探す時は、作成日時も見る。印は公開されるので、古いコメントに書き足されると、回答の起点がずれる。
  - `404`ではあきらめない。トークンが一時的に権限を失った時も、同じ答えが返るためである。あきらめるのは`410`だけとする。
  - 1つのissueの失敗で、ほかのissueのコメントと返信を待たせない。
- 残る点: 質問の後、次に読むまでに1000件を超えるコメントが付くと、古いほうの回答を見落とす（ログに出る。APIで答えられる）。
- 残る点: 条件を満たさない印は、今も知らせない。Triageの人がコメントを書かせられるようになるためである。

### 11.9 GitHubからの起動

**アプリが定期的にGitHubを見に行く**（2026-12-27、利用者の決定。[ADR-0187](../adr/0187-agent-orchestrator-polls-github-for-labeled-issues.md)。同じ日に実装。人の指摘への対応は2026-12-28に実装）。webhookは後で足せる。

| | 見に行く | webhook |
|---|---|---|
| 公開の口 | IAM認証のまま | `PUBLIC`が要る。GitHubはIAMのトークンを付けられない |
| 反応 | 間隔の分だけ遅れる | すぐ |
| 取りこぼし | 次の回で拾える | 再送や突き合わせが要る |

`PUBLIC`はApplication単位の設定なので、今の口まで認証なしになる。webhookを足す場合は、署名を確かめるだけの受け口を別のApplicationにする。

守ること:

- 始めるのは、決めた印（ラベル）が付いたissueだけとする。例外は、定期実行と計画役が始める仕事である（11.5、11.12）。どちらもissueを使わない。
- **印を付けた人と回答した人に、書き込み権限があることをGitHubで確かめる。** Organizationのリポジトリでは、ラベルは書き込み権限のないTriageのロールでも付けられる（[GitHubの文書](https://docs.github.com/en/organizations/managing-user-access-to-your-organizations-repositories/managing-repository-roles/repository-roles-for-an-organization)）。
- 人が担当者になっているissueと、開いたPRがすでに結び付いているissueは始めない。ほかの開いたPRと同じファイルを変えた時は、止めずにPRの本文に書く。
- ほかの人のコメントは、モデルに渡さない。
- 課題の本文は受け付けた時に保存し、後の編集は反映しない。書き込み権限のある人が読んだ内容でも、信用できない入力として扱う。
- 自分のコメントで起きない。利用者のPATを使うと人と同じアカウントになるので、アカウントではなく、コメントに入れた見えない印で見分ける（11.8）。

実装で決めたこと（2026-12-27、issueの見に行き）:

- **GraphQLで一度に聞く。** ラベルを付けた人、担当者、結び付いたPRを1回で取れる。RESTではissueごとに問い合わせが要る。`ETag`は使わない。1回の消費は2点で、2分ごとでも1時間に60点しか使わない（上限は5000点。本物のAPIで確認）。
- 答えに誤りが1つでもあれば、全体を捨てる。読めなかった項目を「担当者なし」「PRなし」と取り違えないためである。
- **条件は3回確かめる。** 一覧、受け付ける時、LLMを使い始める前。順番待ちは、1日の上限で何日にもなりうる。条件を外れていれば`canceled`にし、「3件続けて失敗」にも、1日の件数にも数えない。3回目でissueを読めない時は、外部の停止と同じに扱い、新しい仕事は止めない。
- 見るのは、そのラベルを最後に付けた記録だけとする。前に付けた人の権限は使わない。
- **使った印は、仕事の記録を消した後も残す**（`marks`）。残さないと、90日の後に、開いたままのissueがまた始まる。
- 終わっていない仕事があるissueでは、2つ目を始めない。LLMを使い始めた後に付け直した印は、使ったものとして残す。残さないと、人がPRを閉じた直後にまた始まる。使い始める前なら、前の仕事を取り消し、新しい内容で受け付け直す。PRに`Closes #<番号>`を書くので、PRが開いている間も始まらない。
- 仕事のIDは印から決める。Databaseを復元して記録が消えても、同じブランチを見つけ、PRを二重に作らない。
- **印の後に、書き込み権限のない人がタイトルか本文を変えたissueは始めない。** 印を付けた人が読んだ内容と違うためである。満杯の間は、受け付けまで何日もかかりうる。
- 順番待ちの20件のうち、issueの分は10件までとする。空きをissueが埋め続け、APIから入れられなくなるのを防ぐ。
- 残る穴: 受け付ける前の状態までDatabaseを復元すると、ブランチを作らずに失敗した仕事は、もう一度始まる。
- 既定では動かない。`GITHUB_ISSUE_LABEL`を設定した時だけ動く。
- ほかのPRとの重なりは、pushのたびに調べて、番号とファイルの数だけを書く。調べられなければ、そのことを書き、PRは出す。

**人の指摘への対応:** PRのレビューで、書き込み権限のある人が修正を依頼（Request changes）したら、仕事を再開し、同じPRにcommitを足す。

- 指摘が複数あっても、1回の実行にまとめる。直した後は、検査とAIのレビューをやり直す。
- 対応の回数に上限を付け、超えたら人に知らせて止める。
- 修正の依頼が残っている間は、自動マージしない。

実装で決めたこと（2026-12-28）:

- **`waiting`で待たず、終わった仕事を再開する。** 仕事はこれまでどおり、CIの結果が出たら終える。待たせておくと、`succeeded`になるまで何日もかかり、結果の報告も、定期実行の「前回が終わったか」も遅れる。
- 終わってから14日間、2分ごとにPRを見る（1回に20件まで、順番は毎回変える）。マージ、閉じる、人によるブランチの変更で、見るのをやめる。
- 見るのはRequest changesだけとする。普通のコメントまで指示とみなすと、人どうしの会話で動いてしまう。
- 書き込み権限のある人の最新の判断を先に聞き、依頼が残っている人の分だけ本文を読む。公開のリポジトリでは誰でもレビューできるので、ほかの人のものは取り寄せない。
- どの依頼に応えたかは、公開の記録（`publication`）の`revision`に入れる。pushの前に落ちたら、もう一度行う。応えた後のCIの失敗は、これまでどおり2回まで直す。
- 上限は1回ごとに数え直す。残りだけで直させると、大きな仕事ほど指摘に応えられない。回数の上限（5回）と1日の上限で、費用を抑える。
- 変更なしで終えようとしたら1回だけ促し、それでも変えなければ失敗にして人に知らせる。
- 結果と質問はPRに書く。依頼した人が見ているのはPRだからである。
- 応えた依頼は、レビューのIDで覚える。IDは書き始めた時に付くとみて、順番には使わず、送った時刻で並べる。
- 失敗した依頼は、次の回に「まだ済んでいない」としてもう一度渡す。
- この失敗は「3件続けて失敗」に数えない。1つのPRへの指摘のやり直しで、ほかの仕事まで止まるためである。
- 新しい仕事を止めている間は再開しない。依頼は使わずに残る。

- GitHubでは、自分のPRに修正を依頼できない。GitHub AppでPRを出すことが前提になる（6章、README）。AppのPRには依頼できることを、実物で確かめた（2026-12-28）。

PATに`Issues`の権限が増える（読むだけなら`Read`、コメントもするなら`Read and write`の見込み）。必要な権限は、実際のトークンで確かめる。

### 11.10 決めること

「利用者の決定」と書いたもののほかは提案で、利用者の決定を待つ。

| 項目 | 推奨 |
|---|---|
| 保存先 | Database（Postgres）（2026-12-27、利用者の決定） |
| GitHubからの起動 | 見に行く方式。書き込み権限のある人の印で始める（2026-12-27、利用者の決定。ADR-0187） |
| 仕事をまたぐ、モデルが書く記憶 | 持たない（2026-12-27、利用者の決定） |
| 自動マージする変更の大きさの上限 | 手直しなしでマージできた割合を記録し、小さい値から始めて決める |
| マージ先と競合したPRの扱い | 最初は人に知らせる。多ければ、最新のcommitからのやり直しを自動にする |
| 件数、時間、費用、保持期間の値 | 12章の初期値で始め、実測して直す |
| 本体の停止の見張り | 作らない（2026-12-28、利用者の決定。12.4） |

### 11.11 開発の流れ

すべてのPhaseがそろった時の流れは次のとおり。人の普段の作業は、**自動マージしないPRを読むことと、デプロイを承認すること**になる。新しい機能は、issueで頼む。

| 順番 | 行うこと | 担当 |
|---|---|---|
| 1 | 欲しい機能はissueに書く。欠陥は任せる | **人** |
| 2 | コードから欠陥を探して仕事にする（11.12）。大きな課題を分け、順番を決める（11.13） | 計画役のエージェント |
| 3 | Workspaceで調べて直す。結果が大きく変わる点だけ、issueで質問する | エージェント |
| 4 | 別の新しいWorkspaceで検査を流し、落ちたら直す（10.2） | アプリとエージェント |
| 5 | 別の会話でレビューし、重大な指摘は直して4に戻る（10.8） | レビュー役のエージェント |
| 6 | PRを出し、Actionsの結果を待つ。落ちたら同じPRを直す（10.4） | アプリとエージェント |
| 7 | 条件を満たせば自動でマージする。満たさなければ人に知らせる（10.9） | GitHub（例外は**人**） |
| 8 | マージされた変更をまとめてデプロイする | **人が承認** |

人が自分でissueを書いて印を付けてもよい。PRで修正を依頼すると3に戻る。設定、指示、権限、`.github/`の変更は、この流れに乗せず人が行う。

途中の段階での人の作業は次のとおり。

| 時期 | 人の作業 |
|---|---|
| Phase 6の後 | APIで課題を出し、PRを読んでマージする |
| Phase 8の後 | Actionsの失敗への対応が要らなくなる |
| Phase 10の後 | issueに印を付けるだけで始まる |
| Phase 10bの後 | 条件を満たすPRは、マージも要らなくなる |
| Phase 10cの後 | 欠陥の報告を書かなくてよくなる |

### 11.12 AIによる課題の作成（2026-12-28に書き直し）

計画役のエージェントがコードを読み、**欠陥**を探して仕事にする。人が課題を書かなくても進み、対象リポジトリに目標ファイルが無くても動く。

欠陥を探すモデルは別に指定できる（`PLAN_MODEL`。無ければ`LLM_MODEL`）。見逃した欠陥は後の工程で拾えないためである。見つけた欠陥を直す作業と、課題の整理は`LLM_MODEL`のままとする。

以前は、人の書いた目標ファイルとコードを見比べる案だった。目標ファイルはすべてのリポジトリにあるわけではないので、コードから探すことを基本にした（2026-12-28、利用者の決定）。手動の試し（実装TODOのPhase 10c）では、1ディレクトリから出た4件がすべて再現できた。

**始め方:** 対象リポジトリの設定ファイルに書いた時だけ動く。何もしなければ費用はかからない。

```yaml
planning:
  at: "03:00"            # UTC。schedulesと同じ書き方
  days: [mon, thu]       # 省くと毎日
  paths: [services, pkg] # 省くとリポジトリ全体
```

**計画の1回:**

- 受信箱の仕事の一種とする。同時に動かす数の上限、1日の上限（12.3）、落ちた時の再開が、そのまま効く。Workspaceは開かない。
- 見る範囲は1回に1か所。元のcommitのファイル一覧を、ディレクトリ単位でファイル数の上限以下に分ける。言語やリポジトリの構成には依存しない。
- まだ見ていない所、次に最も前に見た所を選ぶ。前に見た時から中身（gitのtree）が変わっていない所は飛ばす。すべて変わっていなければ、LLMを呼ばずに終わる。
- 道具は読むものと、案を返すものだけ。コマンドの実行と書き込みはできない。
- 案は最大3件。それぞれ、ファイル、起きる条件と誤った結果、今は失敗するテストを書く。同じ範囲で過去に出した案を渡し、繰り返させない。

**案から仕事へ:**

- 案は、計画の仕事の終了と同じトランザクションで保存し、そのまま仕事にする。**issueは作らない。** 直していない脆弱性を公開しないためと、`Issues`の権限を要らなくするためである。案は`GET /works`で見える。
- 直す側には、先に失敗するテストを書き、再現しなければ何も変えずに終えるよう伝える。変更なしは成功とする。**アプリはこの順番を強制しない**（指示だけである）。
- **直したPRは自動マージしない。** 計画から始めた仕事かどうかはDatabaseの列で判定し、モデルの出力は使わない。

**増えすぎを防ぐ決まり:**

- 終わっていないか、PRが開いたままの、計画から始めた仕事が5件以上あれば、次の計画をしない（仮の値）。
- 同じ範囲に、そのような仕事がある間は、その範囲を見ない。
- 案の記録は、仕事を消した後も残す。閉じられた案と失敗した案を、もう一度出さない。
- 次のどれかで、計画だけを止めて知らせる。ほかの仕事は続ける。`POST /resume`で再開する（仮の値）。
  - 計画から始めたPRのうち、直近10件の5件以上を人が閉じた。
  - 案が5件続けて、PRにならなかった（失敗、または再現しなかった）。
  - 計画が3回続けて失敗した。失敗した範囲は後ろに回し、次は別の所を見る。
- **計画と、計画から始めた仕事の失敗は、「3件続けて失敗」に数えない。** 成功も数え直さない。キーを拒否された時は、どの仕事でも全部を止める。
- 計画から始めた仕事の優先度は低とする（11.13）。人が頼んだ仕事が先に動く。
- 計画から始めた仕事は、質問しない。PRが出るまで、だれもその仕事を知らないためである。PRの本文には、モデルが見つけたもので、だれも頼んでいないことを書く。

**限界:**

- 見逃しの数は分からない。
- 文書の少ないリポジトリでは、仕様か意図した動作かを見分けにくい。
- 案は欠陥だけで、新しい機能は出ない。機能は、人がissueや定期実行で頼む。目標ファイルから機能の案を作ることは、必要になるまで作らない。

**リファクタリング（2026-12-29、[ADR-0189](../adr/0189-agent-orchestrator-may-also-refactor-unasked.md)）:** `planning.refactoring: true`の時だけ、同じ1回で欠陥の後にリファクタリングも提案する。仕事の`kind`は`refactor`で、欠陥の修正と同じく、質問せず、自動マージせず、変える所が無ければ成功で終わる。差分は20ファイル、500行まで（`generated`を除く）で、検査の後、レビューの前にアプリが確かめる。人が変更を求めた後は適用しない。

### 11.13 優先順位、依存関係、課題の分解（2026-12-27。優先度と依存関係は実装済み。整理役と分解は2026-12-28に実装）

既定では1件ずつ動かす（11.4、12.1）。課題が増えた時に、**人が順番を決めたり課題を分けたりしなくても進む**ようにする。分解した結果の承認は求めない（2026-12-27、人の関与を最小限にする利用者の方針による）。

**分担:** LLMは案を出し、アプリが検査して保存し、次に動かす仕事はコードの決まった規則で選ぶ。選ぶたびにLLMに聞くと、費用がかかり、同じ状態でも順番が変わりうる。

**計画役の整理:** 計画役（11.12）が、受け付けた課題を1件につき1回だけ読み、次を決まった形で返す。道具はリポジトリを読むものだけとする。

- 優先度（高、中、低）と、その理由
- 終わっていない仕事のうち、先に終わっている必要があるもの
- 1つのPRで終わらない場合だけ、分けた子の課題と、その間の依存関係

整理に失敗したら、優先度は中、依存なし、分解なしとして進める。整理の失敗で仕事を止めない。

**アプリの検査:** 依存関係に循環が無い、依存先がある、子は最大5件、子はさらに分けない（仮の値）。満たさない案は捨て、整理に失敗した時と同じに扱う。

**次に動かす仕事の選び方:** 依存先がすべて終わった仕事から、上の行ほど先に見て選ぶ。

1. すでに始めた仕事の続き
2. 人が付けた優先度（ラベルかAPI）。付けなくても動く
3. 計画役が付けた優先度。24時間待つごとに1段上げ、後回しが続くことを防ぐ（仮の値）
4. 後ろで待っている仕事の数が多いもの
5. 受け付けた順

実装（Phase 8b）で決めたこと:

- 2で優先度が無い仕事は、中とみなす。3は、計画役ができるまですべて中なので、24時間待った仕事だけが上がる。待ち時間は、順番待ちになった時から数え、依存先を待った時間は含めない。
- 人が低とした仕事は、待っても上げない。新しい仕事が続く間は始まらないが、人がそう決めたものとして扱う。
- 4は、直接と間接の両方を数え、終わった仕事は数えない。

**依存関係の決まり:**

- **依存先の完了は、PRがマージされたことで判断する。** 仕事はマージ先の先端から始まるので、マージの前では依存先の変更が入っていない。仕事はPRをマージせずに`succeeded`で終わることもある（11.2）ので、状態では判断しない。マージされた記録を別に持ち、待っている仕事がある間は、終わった仕事のPRも確かめる。
- 依存先を待つ仕事は`waiting`（`dependency`）とする。
- 依存先が失敗したか、PRが閉じられたら、後の仕事は始めない。実装では次のとおりとした。
  - PRが閉じられたか、PRを作らずに終わった時は、後ろの仕事を間接のものも含めて`canceled`にする。アプリの不調ではないので、失敗には数えない。
  - 失敗や取り消しで終わっても、PRが開いていれば待ち続ける。人が直してマージすることがあるためである。
- 依存先が質問の回答を待つ間も、PRを確かめる。答えずにマージされたら`succeeded`、閉じられたら`canceled`で終える。後ろに待つ仕事が無ければ、今までどおり回答か期限まで待つ。
- 依存先には、すでにある仕事だけを指定できる。そのため、人が指定した依存関係は循環しない。計画役の案では検査が要る。
- 依存先を待つ仕事は、順番待ちの上限（20件）に数えず、別に20件までとする。同じ枠にすると、マージされないPRがほかの仕事を締め出す。
- 終わっていない仕事の依存先は、保存期間を過ぎても消さない。消すと、マージされていないのに始まる。

**分けた課題の決まり:**

- 親は子が終わるまで`waiting`（`children`）とし、自分ではコードを変えない。
- 子の権限は親を超えない。自動マージの条件（10.9）は親から引き継ぐ。
- 子のステップ数とトークン数は子ごとに数え、1日の上限（12.3）にも含める。
- 子がすべてマージされたら、計画役が親の課題とコードを見比べる。足りなければ、残りを子として足す。
- 子が失敗したら、残りの分け方を計画役が立て直す。**足すことと立て直すことは、合わせて1回までとし、それでも終わらなければ親を失敗にして人に知らせる。** 人が閉じたPRの変更は、立て直しでも作り直さない。
- **`merge: manual`のリポジトリでは分けない。** 子の数だけ人のマージが要り、人の作業がかえって増えるためである。

**同時に動かすのは1件のまま**なので、依存関係を持っても全体は速くならない。得られるのは、正しい順番と、大きな課題を扱えることである。並列にするのは、実測で足りないと分かってからとする（12.1）。

実装で決めること（2026-12-28。「利用者の決定」と書いたもののほかは、コードを読んで決めた）:

**有効化と整理の実行**

- 設定ファイルに`triage: true`を書いた時だけ整理する（利用者の決定）。書かなければ、費用も動きも今までと同じである。
- 整理は、仕事の最初の実行として行う。次の仕事を選ぶ時は、始めた仕事の続きの次に、まだ整理していない仕事を選ぶ。順番を決める前に整理が終わるようにするためである。整理だけの実行は、「始めた」とも1日の件数とも数えない。使ったトークンは1日の上限に数えるが、仕事の上限からは引く。
- 整理するのは、人がAPIかissueで頼んだ仕事だけとする。定期実行、計画役が始めた仕事、分けた子、再開した仕事は整理しない。
- 一時的な停止では、整理しないまま待ってやり直す。ほかの失敗では、整理済み（優先度は中、依存なし、分解なし）とする。

**依存関係**

- 整理役が依存先に指定できるのは、渡した一覧（終わっていないか、PRがまだ開いているかもしれない仕事）だけとする。循環になる辺は、保存する時に捨てる。
- 推測した依存先を7日待っても決まらなければ、依存を外して始める。だれも判断しないPRが、人の依頼を止め続けないようにするためである。
- 整理役が推測した依存先が、マージされずに終わった時は、**依存を外して始める**（利用者の決定）。人が指定した依存先は、今までどおり後ろを取り消す。

**分解**

- 分けるのは、`merge: auto`で、自動マージが止まっていない時だけとする。子は2件から5件で、依存先は前の番号の子だけにする（循環ができない）。
- **子は1件ずつ順に作る。** 次の子は、前の子がマージされてから始める。同じcommitから並べて作ると競合するためである（Kindの通しで、独立した4件がどれも`README.md`を変え、3件がマージできなかった。2026-12-28）。順番だけの依存は、推測した依存と同じく、前の子がマージされずに終われば外す。終わっていない子は合わせて20件までとし、超える時は分けない。子は順番待ちの上限に数えない。
- **子は質問しない。** 子の質問を親のissueに並べると、返信がどの質問への回答か分からないためである。人が決めることが残る課題は、分けないように整理役に伝える。分けなければ、今までどおり質問できる。
- 子はissueに結び付けない。子のPRに`Closes #N`を書くと、最初のマージで親のissueが閉じる。結果は、親が終わる時に親のissueに書く。issueはアプリからは閉じない。
- 子の課題文はアプリが書き、整理役の文は引用（データ）として入れる。元の依頼も添える。子の人の優先度は親から引き継ぐ。
- 分けた後に止めるには、親を取り消す。子も止まる。子の実行の前には、親のissueの印や担当者を確かめない。

**親の終わり方**

- 子がすべて片付いた（マージされたか、PRを作らずに終わったか、PRが閉じられた）ら、親の実行で、元の課題とコードを見比べる。
- 残りが無ければ、親は`succeeded`となり、マージされたと記録する。親に依存する仕事は、この記録で始まる。
- 残りがあれば子を足す。足すのは1回までで、それでも残れば親を失敗にする。
- 子が1件もマージされていない時は、モデルが残り無しと答えても親を失敗にする。`merge: manual`に変えた後は、子を足さない。
- 子がすべて終わって6時間たっても、PRが開いたままで親が進まなければ、人に知らせる。
- **人が子のPRを閉じた時と、子を取り消した時は、立て直さずに親を失敗にし、残りの子もすぐに止める。** 作り直さないという決まりを、モデルの判断に頼らずに守るためである。
- 見比べに失敗した時は、子がすべてマージされていれば完了とし、そうでなければ失敗にする。
- 親の失敗は「3件続けて失敗」に数えない。子の失敗を数えているためである。

## 12. 非機能要件（2026-12-27。12.2、12.3の1日の上限、12.4の`GET /status`とログと知らせ、12.5の保持、12.7の更新と止める手段を実装）

1つの導入で、1つのリポジトリを、小さな構成で扱う前提である。**値はどれも仮の初期値で、実測して直す。** 設定で変えられるようにするのは、利用者が変える理由のあるもの（件数、費用、保持期間）だけにする。

人の関与を最小限にするので（10.1）、**止まったまま、または失敗を繰り返したまま気付かれないこと**を、最も避ける。

### 12.1 目標

| 項目 | 初期値 |
|---|---|
| 可用性 | 本体は1つで、冗長化しない。更新や障害で数分止まることを許す |
| 仕事を失わない | 受け付けの応答を返した仕事は、本体が落ちても失わない |
| 復旧 | 本体が落ちてから10分以内に、自動で仕事を再開する（ワーカーの期限は5分）。Kindの1回の実測は、合図なしの停止で9分（期限切れまで約5分、認証の拒否が解けるまで約4分）、合図ありの終了で約5秒。Podの起動直後に落としたので最悪に近い条件だが、余裕は約1分しかない |
| 受付 | 1秒以内に仕事のIDを返す |
| 同時に動かす数 | 1件 |
| 待ちの件数 | 最大20件。超えたら断る。回答を待つ仕事は数えない |
| 1日の上限 | 始める仕事10件、1000万トークン |
| 1件の上限 | 50ステップ、100万トークン（`claude`エンジンでは500万）。実行のやり直しは3回まで |
| 休止の期限 | CIは6時間、人の回答とレビューは7日 |

1回の実行に45分かかり続けると、1日に約30回が限界である。CIや人を待つ間は次の仕事を進めるので、待ち時間はこれに入らない。足りなくなったら、同時に動かす数を増やす前に、1件の時間の内訳を見る。

**並列実行（2026-12-30に実装、[ADR-0190](../adr/0190-agent-orchestrator-may-run-several-works-at-once.md)）:** 処理量ではなく、人の依頼が頼まれていない仕事の後ろで待つことを避けるために、同時に動かす数を設定で選べる。

| 設定 | 既定 | 意味 |
|---|---|---|
| `MAX_CONCURRENT_WORKS` | 1 | 同時に動かす仕事の数 |
| `MAX_CONCURRENT_UNASKED_WORKS` | 1 | そのうち、頼まれていない仕事（欠陥探しと、人の修正依頼がまだ無い欠陥の修正、その分解した部分）の数 |
| `MAX_WORKSPACES` | `MAX_CONCURRENT_WORKS`+1 | 全仕事のWorkspaceの合計。`MAX_CONCURRENT_WORKS`+1以上。空きが無い仕事は、Workspaceを作る前にアプリの中で待つ |
| `MAX_CONCURRENT_WORKS_PER_POD` | `MAX_CONCURRENT_WORKS` | 1つのプロセスが動かす数（水平スケール用） |

- 1つのPodの中で、定期処理のgoroutineと、実行ごとのgoroutineに分ける。`/healthz`は、どれか1つの実行が時間の上限を超えて固まれば失敗する。
- 1日のトークン上限は、実行中の仕事がこれから使いうる量（1件の上限から使った分を引いた量）を予約とみなす。予約のせいで足りない時は、翌日に回さず、1分後にやり直す。
- 自動マージは、条件の確認からマージまでを1件ずつにする。2件目は、1件目がマージした後のマージ先のCIを待つ。自動マージの停止は、マージの直前にもう一度読む。
- Volumeの共有リポジトリへの書き込みは、1つずつにする。

**水平スケール（2026-12-31に実装。Kindでの確認はまだ。プラットフォーム側は[ADR-0191](../adr/0191-applications-with-only-rwx-volumes-may-run-several-replicas.md)）:** 同じDatabaseとVolumeを使う複数のプロセスが、仕事を分け合う。

- 自動マージ、共有リポジトリへの書き込み、定期処理の担当は、Postgresのセッションのadvisory lockで1つにする。外部を呼ぶ間も持つので、プール外の専用接続を使う。持ち主が消えれば接続が切れて外れる（ホストごと落ちた場合はTCPのkeepaliveで約30秒）。マージの直前には、ロックの接続が生きていることを確かめる。
- 定期処理は担当のプロセスだけが行う。仕事を取って実行するのは、全プロセスで行う。
- Workspaceの枠はDatabaseに行を持ち、実行中の仕事の分だけを数える。期限を失った仕事の枠は、数から外れる。
- 実行は、期限の時刻で止める。更新の返事を待っている間も止まるので、別のプロセスが取り直した後にpushが始まらない。
- 別のプロセスで受けた取り消しは、次の期限の更新（最長で約1分）で伝わる。
- 定期処理の担当が替わる瞬間は、2つのプロセスが定期処理を行いうる。revertのpull requestは、決まった名前のブランチと既存の確認で1つになる。人への知らせは、まれに二重になる。

### 12.2 障害時の動き

| 起きたこと | 動き |
|---|---|
| 本体が落ちた | 期限が切れた後に取り直す（11.4） |
| 質問に誰も答えない | 7日で失敗にする（`no_answer`）。その間、ほかの仕事は進む |
| 本体の処理が固まった | ワーカーの動きを`/healthz`に含め、再起動させる。外部サービスの停止では異常にしない |
| 更新で止められた | 新しい仕事を取らず、Workspaceを片付けて期限を手放す。猶予は30秒ほどなので、間に合わない分は11.4の取り直しに任せる |
| LLM、GitHub、Minerva APIが一時的に使えない | `waiting`にし、やり直す（1分ごとに10回、その後は32分まで間隔を広げる）。やり直しの回数には数えない。50回（約1日）続いたら失敗にする |
| LLMやGitHubがキーを拒否した、Minerva APIの権限が足りない | やり直さない。新しい仕事を止めて、人に知らせる |
| Minerva APIへの認証が拒否された | 一時的な停止と同じに扱う。アプリのIDはプラットフォームが配るので、人は入れ替えられない。トークンの交換は1回だけなので、コンテナだけが落ちた時は、次のトークンが置かれるまで約8〜9分、拒否が続く |
| Databaseが使えない | 受け付けを断り（`503`）、pushもコメントもしない |
| 仕事が3件続けて失敗した | 新しい仕事を止めて、人に知らせる。再開は人が行う |

### 12.3 費用

- 上限は、LLMを呼ぶ前に確かめる。呼び出しの途中で超えた分は、次の呼び出しの前に止まる。
- 1日の上限は、10件と1000万トークンを既定とする（`DAILY_MAX_WORKS`、`DAILY_MAX_TOKENS`。2026-12-27に実装）。達したら、残りの仕事は失敗にせず、翌日（UTC）まで`queued`で待たせる。
  - **1件が使いうる残りの全部が、今日の残りに収まる時だけ、LLMを使い始める。** 途中で止めると、使った分が無駄になる。このため、使った量が上限に届く前に、新しい仕事を始めなくなる。例えば1件の上限が500万なら、今日の分が500万を超えた後は始めない。
  - 始めた仕事は、上限に達してもCIの結果は確かめる。直すのにLLMが要る時に、翌日へ回す。
  - 超えうるのは、1件の上限を最後の呼び出しで超えた分と、日付をまたいだ実行の分だけである。
- 検査、AIのレビュー、修正、やり直しの分も、同じ上限に含める。
- 常時かかる費用は、本体1つと`db.nano`1つである。Workspaceは実行中だけ使う。

### 12.4 監視と知らせ

**Minervaは、利用者のアプリ独自のメトリクスとアラートを扱わない**（[ADR-0079](../adr/0079-workload-observability-service-victorialogs-and-fixed-metrics.md)、[workload-observability-design.md](./workload-observability-design.md)でスコープ外）。使えるのは、ログと、CPUやメモリなどの共通のメトリクスだけである。このため、アプリが自分で数え、自分で知らせる。

- **状態を見る口:** `GET /status`で、次を返す。値はDatabaseの記録から計算する。
  - 待ちの件数と、最も長い待ち時間
  - 成功、失敗、休止の件数と、失敗の理由の内訳
  - 今日のトークン数と、上限までの残り
  - 1件あたりの時間とトークン数
  - 人を呼んだ回数、手直しなしでマージできた割合、マージ後に戻した件数
- **知らせる場所:** 対象のリポジトリに、アプリが使うissueを1つ作り、そこにコメントする。GitHubに書けない時は、ログと`GET /status`だけになる。
- **知らせること:** 新しい仕事を止めた時、待ちが6時間を超えた時、1日の上限に達した時。同じ内容は1日1回までにまとめる。
- 実装で決めたこと（2026-12-27、知らせ）:
  - **出来事ではなく、今の状態から導く。** 1分ごとに、知らせるべき状態かをDatabaseから計算し、その日（UTC）にまだ送っていないものを送る。落ちても失われず、止まったままなら翌日もまた知らせる。
  - 人が再開した後にまた止まったら、同じ日でも知らせる。再開した人は、動いていると思っているためである。
  - 人が止めたことは知らせない。1日の上限は、待っている仕事がある時だけ知らせる。
  - 待ちは、止めている間と、1日の上限で始められない間を除いて数える。除かないと、日付が変わった直後や再開の直後に、誤って知らせることになる。外部の停止で`waiting`の仕事は対象にしない（約1日で失敗になり、3件続けば「止めた」として知らせる）。
  - 送れなくても仕事は止めない。`Issues`の権限が無いトークンも、キーの拒否とはみなさず、15分ごとにやり直す。
  - issueとコメントには、推測できないIDを見えない形で入れる。応答を受け取れなかった時は、送り直す前にそのIDで探す。
  - 文は固定で、件数と仕事のIDだけを入れる。リポジトリが公開でも、課題文やモデルの文は出ない。
- **本体の停止の見張り:** 本体は、自分が止まったことを知らせられない。別のJobで見張る案があったが、作らない（2026-12-28、利用者の決定）。固まった場合はlivenessのprobeが再起動する。止まったままの場合は、知らせは届かない。`/healthz`か`GET /status`で確かめる。
- **ログ:** 1行1件のJSONで、仕事と実行のIDを必ず付ける。課題の本文、モデルの文、道具の中身は出さない。失敗の理由の文にはこれらが混ざりうるので、ログには種類（`failure_code`）だけを出し、文は`GET /works/<id>`で見る。

### 12.5 データ

| データ | 保持 |
|---|---|
| 終わった仕事の記録（課題文、進み具合、結果） | 90日で消す |
| 日ごとの集計（件数、トークン数） | 1年 |
| 作業の続きのcommit | 仕事が終わったら消す（1時間ごとの掃除） |
| `tasks/<task_id>/` | 今と同じ（4章） |

- 保存する前に、資格情報を消す（`Redact`）。課題文には利用者の情報が入りうるので、読めるのはアプリを呼べる人だけにする。
- **バックアップ:** Databaseの標準のもの（日次とWAL、7日分）を使う。Volumeは控えを取らない。`shared/`はGitHubから作り直せ、失われた作業の続きはやり直す。
- **復元した後:** 記録が古い状態に戻る。仕事を動かす前に、GitHubのブランチとPRを突き合わせ、終わっている仕事を閉じる。二重に出さない仕組み（11.8）も効く。

### 12.6 安全性

5章、6章、10.7〜10.9、11.7、11.9のとおり。運用として次を足す。

- キーとトークンの期限を、READMEの手順に書く。期限切れは12.2の知らせで気付ける。
- イメージの依存とベースイメージを、定期的に更新する。
- 誰が仕事を始め、取り消し、答えたかを記録する。APIでは`X-Minerva-Principal-Id`を使う。同じEnvironmentからは偽れる（5章）ので、専用のEnvironmentで動かす前提の記録である。

### 12.7 運用

- **更新:** Databaseのスキーマは、本体の起動時に更新する。`Recreate`なので、古い版と同時には動かない（11.4）。スキーマを戻す仕組みは持たず、前の版に戻す時はバックアップから復元する。
- **版の入れ替え:** 評価課題で前の版と比べ、別のProjectで通してから、人が承認して入れ替える（手順はREADMEの「Replacing the version」）。
- **資源:** 本体のCPUとメモリは、`openai`と`claude`（10.7）のそれぞれで実測し、マニフェストに書く。今は指定していない。
- **止める手段:** 新しい仕事を止める、再開する、仕事を取り消す、の3つをAPIに用意する。急ぐ時は、Applicationの停止（`SuspendApplication`）を使う。

### 12.8 確かめ方

目標は、Kindで次を実際に起こして確かめる。

- 実行中に本体を強制終了する
- 偽のLLMとGitHubを止める、`401`と`429`を返させる
- Databaseを止める、バックアップから復元する
- 20件を続けて入れる

その後、minervaでの自己開発（Phase 12）で2週間動かし、12.1の値を見直す。
