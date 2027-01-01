# ADR-0121: privateリポジトリのデプロイをGitHub App（installation token）で行い、先にGitCredential管理APIを備える

**Date**: 2026-10-20
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0084](0084-git-source-credentials-webhook-autobuild-and-registry-build-cache.md)で、privateリポジトリのcloneは`GitCredential`（HTTPSトークン／SSHデプロイキー）で扱うと決め、ビルド側（`Build.spec.source.git.credentialRef`、clone用initContainerへの隔離、`GIT_ASKPASS`、ホスト固定）は実装済みである。しかし次の2点で、ユーザーはprivateリポジトリをデプロイできない。

1. **`GitCredential`を登録する手段がない**。protoにあるのは`credential_ref`だけで、CRDとSecretを作るRPC・CLI・Consoleが存在しない。
2. **GitHubでの運用に向かない**。長寿命のPAT／デプロイキーをユーザーが発行・保管し、リポジトリごとにwebhookとシークレットを手で設定する必要がある。PATは発行者個人に紐づき、権限も広くなりがちである。

ADR-0084は「GitHub App連携は見送り、必要になった時点で別ADRで追加する」としており、[ADR-0120](0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)もPhase 2としてこのADRを予告している。GitHubは主要な利用先であり、ApplicationとFunction（`DeployFunction`の`source.git`も同じ`Build`を使う）の両方で必要になったため、ここで覆す。

制約は次のとおり。

- 省リソース方針に従い、常駐コンポーネントは増やさない（Application Serviceに寄せる）。
- ビルドコンテナ（テナントのコードが動く）に資格情報を渡さない（ADR-0069、ADR-0084）。
- Application Serviceは現在K8s（CRD／Secret）のみで状態を持ち、Postgresを持たない。
- セルフホストのGitLab／Giteaは引き続き`GitCredential`の汎用種別で扱う。GitHub Appは追加であり、置き換えではない。

## Decision

### 1. 先に`GitCredential`の管理APIを備える（Phase 1）

GitHub Appの有無によらず必要な前提として、Application Serviceに次を追加する。

- `CreateGitCredential` / `ListGitCredentials` / `GetGitCredential` / `DeleteGitCredential`。スコープはEnvironment（現行のCRDのNamespaceと同じ）。
- 秘密値（トークン、SSH秘密鍵、`known_hosts`）は書き込み専用で、どのRPCも返さない。受け取った値は`GitCredential`と同じNamespaceのK8s Secretに保存し、CRDには置かない（ADR-0084のまま）。
- 権限は`application.gitcredentials.read`／`application.gitcredentials.write`を新設し、`seed-iam-permissions`に含める。作成・削除は監査ログに残す（値は残さない）。
- CLI（`minerva git-credentials ...`）、SDK、Web Console（Environment設定画面）、MCPを同じ変更で揃える。既存の`--git-credential`／`credential_ref`はこのRPCが返すIDを指す。
- 使用中（`Application.spec.autoBuild.credentialRef`や保持中のBuildが参照）の`GitCredential`は削除を拒否する。

### 2. GitHub Appはオペレーターが1デプロイにつき1つ登録する

- GitHub Appの作成と登録は、プラットフォームのオペレーターが行う。テナントがAppを作ることはしない。Appの設定（App ID、client ID、client secret、秘密鍵、webhookシークレット）は、`SecretResolver`の参照（`env:`／`file:`。[ADR-0120](0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md) Decision 3と同じ仕組み）でApplication Serviceの設定に渡す。DBやAPIには保存せず、設定に値は直接書けない。秘密鍵は高価値で、変更頻度が低いため、API経由の登録は設けない。
- Appに付ける権限は`Contents: Read-only`と`Metadata: Read-only`だけ。購読するイベントは`push`、`installation`、`installation_repositories`。`Contents: Write`、PR、Checksなどは付けない。
- Appが未設定のデプロイでは、GitHub App関連のRPCは`FAILED_PRECONDITION`を返し、Phase 1の`GitCredential`だけが使える。
- github.com専用とし、GitHub Enterprise Server対応はスコープ外（要望が出た時点で、API base URLの設定追加で足りる見込み）。

### 3. インストールのProjectへの紐づけ

- ユーザーはConsole／CLIの「GitHubと連携」から、GitHub上でAppをインストールする。戻り先では、インストールIDをProjectに紐づける。
- **インストールIDの横取りを防ぐ**: コールバックのURLに書かれたインストールIDだけを信用しない。AppのOAuth（"Request user authorization during installation"を有効にする）で得たユーザートークンで`GET /user/installations`を呼び、そのユーザーが実際にそのインストールへアクセスできることを確認してから紐づける。確認後、ユーザートークンは破棄し保存しない。
- `state`はMinervaが署名し、`(project_id, 操作したprincipal_id, 有効期限)`を含める。有効期限は10分、1回限りで、コールバック側で`principal_id`が一致することを確認する。
- **1つのGitHubインストールが紐づくProjectは1つだけ**にする。複数Projectへの紐づけを許すと、あるテナントがインストール済みのリポジトリを別テナントが使えてしまう。同じGitHub Organizationを複数Projectで使いたい場合は、GitHub側で別のインストールを作る（リポジトリの選択をインストール単位で分ける）。
- **例外: 紐づけ先のProjectが削除予約中（`DELETE_REQUESTED`）なら、別のProjectへ移せる**（2026-12-12追加）。削除予約中のProjectは書き込み権限が落ちる（[ADR-0090](0090-nats-jetstream-for-platform-state-events-and-project-state-authz.md)）ので自分では解除できず、猶予の最長30日、同じインストールをどのProjectにも紐づけられなかった。移せるのは、移し先の`application.gitcredentials.write`を持ち、GitHubのOAuthでそのインストールにアクセスできると確認できた人で、通常の紐づけと同じ条件にする。元の連携をした本人に限る案は採らなかった。代償として、そのインストールの一部のリポジトリを読めるだけの利用者でも、削除予約中のProjectの紐づけを移せる（GitHub側でAppを入れ直せば今でも別のProjectに紐づけられる）。元のProjectを復元しても紐づけは戻らず、残った`GitCredential`はトークンを発行できない。状態はApplication ServiceがProject Serviceの`GetProjectState`で確かめ、確かめられないときは移さない。移した事実は両方のProjectの監査ログに残す（解除と紐づけ）。
- 紐づけは`GitHubInstallation` CRD（Application Serviceの管理Namespace、テナントのNamespaceの外）に保存する。持つのは`installationID`、アカウントのlogin／種別、`repositorySelection`、`status`（`Active`／`Suspended`／`Deleted`）、`projectID`、作成者だけで、**秘密値は持たない**。
- 紐づけの作成・解除は`application.gitcredentials.write`が要る。解除は、そのインストールを使う`GitCredential`が残っていれば拒否する。

### 4. repoごとの`GitCredential`（`github-app`種別）と、トークンの発行

- `GitCredentialType`に`github-app`を足す。この種別の`GitCredential`は秘密値のSecretを持たず、`spec.github {installationRef, repositoryID, repositoryFullName}`だけを持つ。`host`は`github.com`に固定する。
- 作成時（`CreateGitCredential`）に、`ListGitHubRepositories`（そのインストールからアクセスできるリポジトリの一覧）で選ばせ、選択したリポジトリのIDを保存する。`Application`／`DeployFunction`／`TriggerBuild`は従来どおり`credentialRef`にこの`GitCredential`のIDを渡すだけでよく、**Build、Application、Functionの契約は変わらない**。
- **installation tokenはBuild Podの作成時に発行する**。Buildはキューで待つ可能性があり、トークンの有効期限は1時間のため、Build作成時ではなく`build-controller`がPodを作る直前に発行する。発行はApplication Serviceの信頼済みシステムサービス専用RPC（`MintGitHubInstallationToken`、Platform系。テナントのRPCとは別にし、[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の信頼済みSAだけが呼べるガードを付ける）で行う。App秘密鍵はApplication Serviceのプロセスだけが持ち、`build-controller`には渡さない。
- 発行時は`POST /app/installations/{id}/access_tokens`に`repository_ids: [<対象1件>]`と`permissions: {contents: read}`を指定し、**1リポジトリ・読み取りのみ**に絞る。インストールからそのリポジトリが外されていればGitHubが拒否するため、その場で失敗する。
- 発行の前に、Application Serviceは多層防御として`GitCredential`→`GitHubInstallation`→`projectID`をたどり、**BuildのProjectと一致すること**と`status=Active`を確認する。
- 発行したトークンは、既存のしくみにそのまま載せる。`build-controller`が、`username=x-access-token`、`token=<installation token>`のHTTPSトークン形式のSecretをBuildをownerとして一時作成し、clone用initContainerにだけマウントする（ADR-0084 Decision 1）。ビルド・pushコンテナには渡さず、`GIT_ASKPASS`とログのマスクも既存のまま使う。トークンは永続化せず、Build削除でSecretごと消える。
- **Git URLは省略できる**。`github-app`の`GitCredential`はリポジトリを1つ選んでいるため、`credential_ref`にそれを指定したBuild（`TriggerBuild`／`DeployFunction`）と`autoBuild`は`url`を空にでき、サーバーが`https://github.com/<owner>/<name>.git`（選択時に記録した`repositoryFullName`）で補う。補った値はBuild／Applicationに保存する（Webhookの照合は従来どおり保存済みの`autoBuild.url`を使う）。`url`を明示した場合はそのまま使い、これまでどおりhost照合の対象になる。`https-token`／`ssh-key`では省略できない。GitHub側でリポジトリ名を変更しても、リダイレクトで読めるが保存名は古いままで、認証情報の作り直しで更新する。
- トークン発行の失敗（App設定の欠落、インストールの`Suspended`／`Deleted`、リポジトリの除外）は、Buildの`status`に`GitHubInstallationUnavailable`などのreasonで残し、クライアントに再試行を促す。Appの秘密鍵は、GitHubが複数鍵の併存を許すため、新旧を並べて置換することでローテーションする。

### 5. webhookはApp単位で1本にする

- GitHub Appのwebhookは、リポジトリ単位ではなくApp単位で1つのURLに全インストール分が届く。`cmd/application-webhook`に`/webhooks/github-app`を追加する。ADR-0084のTraefik専用パス、レート制限、ボディ上限（1MiB）を同様に適用し、テナント向け`apps` entryPointには載せない。
- 認証はAppの共通webhookシークレットによる`X-Hub-Signature-256`のHMAC検証（定数時間比較）。検証に失敗したら本文を処理しない。リポジトリごとのシークレット発行・ローテーションは、`github-app`の`GitCredential`を使うApplicationには不要になる。
- `push`は、`installation.id`と`repository.id`から`github-app`の`GitCredential`を引き、その`credentialRef`を持つ`autoBuild.enabled`のApplicationのうち、`branch`が一致するものにだけBuildを作る。以降（`(application_id, コミットSHA)`の重複判定、`CreateBuild`の信頼済みSA、監査`trigger=webhook`、429、`autoActivate`は既定オフ）はADR-0084のまま共用する。GitHubの再送に備え、`X-GitHub-Delivery`もログと監査に残す。
- `installation`（`suspend`／`unsuspend`／`deleted`）と`installation_repositories`（`removed`）で、`GitHubInstallation`の`status`と、影響を受けるrepoの`GitCredential`を使用不可として反映する。この反映は状態の補正であり、権限の根拠ではない（権限の根拠は発行時のGitHubの応答）。
- Functionの自動ビルド（push契機の`DeployFunction`）はスコープ外。現行のFunctionにはwebhookによる自動デプロイがなく、別途Functionの設計として扱う。Functionは`github-app`の`credentialRef`で手動デプロイできる。

### 6. 段階

1. **Phase 1**: `GitCredential`管理API（RPC、権限、監査、CLI、SDK、Console、MCP）。`https-token`／`ssh-key`でprivateリポジトリを使えるようにする。これだけでGitHub以外にも効く。
2. **Phase 2**: GitHub App設定の読み込み、`GitHubInstallation` CRD、紐づけフロー（OAuth検証つき）、`github-app`種別、`MintGitHubInstallationToken`、`build-controller`の発行呼び出し。手動のBuild／`DeployFunction`／`CreateApplication`でprivateリポジトリを使える。
3. **Phase 3**: `/webhooks/github-app`、`autoBuild`との接続、`installation`系イベントの反映。
4. **Phase 4**: Consoleのリポジトリ選択UI、CLI／SDK／MCP、docs-portal、運用手順（Appの作成手順、権限、鍵ローテーション）。

各Phaseで`application-execution-implementation-todo.md`の「privateリポジトリのデプロイ」節と、Function側の`function-implementation-todo.md`の「ADR-0121」節を更新する。

### 7. 実装での確定事項（2026-10-20）

- `GitHubInstallation`のCRD名は`ghi-<installationID>`。名前の一意性が「1インストール＝1Project」を保証する（2回目の紐づけは`AlreadyExists`）。状態は`status.state`に持ち、オブジェクトはPlatformクラスタの管理Namespaceにだけ置く（ワークロードクラスタには置かない）。
- `state`の「1回限り」はサーバー側の使用済み記録ではなく、GitHubが1回しか交換させないOAuthの`code`で担保する。署名・期限（10分）・Project・principalの一致は`state`自身で検証する。
- 署名鍵はApp client secretからHMACで導出し、専用の設定を増やさない。
- `installation_repositories`イベントは受信して確認応答するだけで、`GitCredential`には反映しない。リポジトリの除外はトークン発行時にGitHubが拒否する（`GitHubInstallationUnavailable`）ため、状態を持たないほうが取りこぼしで過剰な権限を残さない。
- Pushの対象は、`(installation.id, repository.id)`ラベルで引いた`github-app`のGitCredentialを`autoBuild.credentialRef`に持つApplicationのうち、ブランチ一致かつ`autoBuild.url`がそのリポジトリのものに限る（別リポジトリのURLはトークンで読めないため、無駄なBuildを作らない）。さらにインストールの紐づけ先ProjectがGitCredentialのProjectと一致し`Active`であることを再確認する。
- トークン発行の一時的な失敗（GitHubの5xx・レート制限・Application Serviceの`UNAVAILABLE`）は、Buildを失敗させずreconcileの再試行に任せる。再試行しても直らない失敗（`FAILED_PRECONDITION`／`NOT_FOUND`）はBuildを`GitHubInstallationUnavailable`で失敗させる。

## Alternatives Considered

### Alternative 1: `GitCredential`（PAT／デプロイキー）の管理APIだけにする
- **Pros**: 最小コスト。GitLab／Giteaにも効く。GitHub Appの登録やインストールのフローが要らない
- **Cons**: PATは発行者個人に紐づき、広い権限を持ちやすい。長寿命で、漏洩時の影響が大きい。リポジトリごとにwebhookの設定が手作業になる
- **Why not**: これはPhase 1として含める。GitHubでの本命の運用にはならないため、GitHub Appを追加する

### Alternative 2: ユーザーのOAuthトークンでcloneする
- **Pros**: Appのインストールが要らない
- **Cons**: ユーザー個人の権限でクラウドが動くため、退職や権限変更で突然ビルドが壊れる。権限（`repo`スコープ）が広すぎる。ユーザートークンの保管が要る
- **Why not**: 最小権限と、個人に依存しない運用を満たせない

### Alternative 3: 複数Projectが1つのGitHubインストールを共有できるようにする
- **Pros**: 同じOrganizationを複数Projectで使いやすい
- **Cons**: あるテナントが、別テナントがインストールしたリポジトリにアクセスできる経路になる。Projectごとのリポジトリ許可リストが別途要る
- **Why not**: v1では隔離の単純さを優先する。必要になれば、Projectごとのリポジトリ許可リストを付けたうえで別ADRで緩める

### Alternative 4: installation tokenをBuild作成時に発行してSecretに入れる
- **Pros**: `build-controller`がApplication Serviceを呼ばなくて済む
- **Cons**: 1時間の有効期限が、キューの待ち時間で切れる。切れたトークンのBuildが失敗する
- **Why not**: 発行はPod作成の直前にする

### Alternative 5: `build-controller`にApp秘密鍵を持たせて直接発行する
- **Pros**: 呼び出し1段が減る
- **Cons**: 高価値の秘密鍵を持つコンポーネントが増え、`build-controller`の漏洩時の影響が大きくなる
- **Why not**: 秘密鍵をApplication Serviceだけに閉じる

### Alternative 6: インストールの紐づけをPostgresに保存する
- **Pros**: 照会や一覧が書きやすい
- **Cons**: Application Serviceに新たにDB依存が入る。保存するのは秘密のないメタデータだけで、CRDで足りる
- **Why not**: 省リソース方針と、既存の状態管理（K8s）に合わせる

## Consequences

### Positive
- ユーザーはPATを発行・保管せずに、選択したリポジトリだけを、読み取り専用で、短命なトークンでデプロイできる
- Build、Application、Functionの契約と、clone用initContainerの隔離は変わらない（`credentialRef`と一時Secretを再利用する）
- GitHub Appのwebhookが1本になり、リポジトリごとのシークレット設定が要らなくなる
- Phase 1で、GitHub以外のprivateリポジトリも使えるようになる
- 秘密鍵はApplication Serviceのプロセスに閉じ、紐づけのメタデータにも秘密値がない

### Negative
- オペレーターがGitHub Appを作成・設定する運用手順が増える（Appが未設定のデプロイではPhase 1だけが使える）
- Pod作成のたびにApplication Serviceへの呼び出しとGitHub APIへのリクエストが増える。`build-controller`はApplication Serviceの可用性に依存する
- 1インストール＝1Projectのため、同じOrganizationを複数Projectで使うにはGitHub側でインストールを分ける必要がある
- 新しいCRD（`GitHubInstallation`）、Platform系RPC、公開パス（`/webhooks/github-app`）が増える
- GitHub Enterprise ServerとGitLab Appは対象外

### Risks
- インストールIDの横取り（他人のインストールを自分のProjectに紐づける）。OAuthによるユーザーのアクセス確認と、署名・期限・1回限りの`state`を必須にし、確認なしでは紐づけない。テストはこの経路を先に書く
- webhookの署名検証漏れは、無関係なBuildの作成につながる。検証は必須で、失敗時は本文を処理しない（ADR-0084と同じ）
- Platform系RPCは、信頼済みSAであれば誰でも呼べる（信頼済みSA同士の分離はしない方針）。トークン発行の対象は、BuildのProject一致と`status=Active`の確認で限定する
- GitHub APIのレート制限・障害。発行失敗はBuildの`status`に残し、クライアントの再試行に任せる。キャッシュは設けない（トークンの再利用はスコープ・有効期限の管理を増やす）
- `installation`イベントの取りこぼし。状態は補正であり、権限の根拠は発行時のGitHubの応答にあるため、取りこぼしがあっても過剰な権限にはならない

## 未決事項

- トークンの発行呼び出しが失敗したBuildの扱い（自動再試行の回数と間隔）。Phase 2で、既存のBuild再試行の方針に合わせて決める
- GitHub Enterprise Server対応の要否
- FunctionのpushによるGitHub連携の自動デプロイ

## 実機の確認（2026-11-28、OCIの3クラスタと実際のGitHub App）

- 通った: Appの連携、privateリポジトリのサブディレクトリからのApplication（Dockerfile）とFunction（ソース）のデプロイ（w1）、pushのwebhookからの自動ビルド（pushの約6秒後に `trigger=webhook`）、webhookの送信元ごとのレート制限。
- 確認した制約: 1つのインストールは1つのProjectにだけ連携できる（決定どおり）。別のProjectへ移すには、GitHub側でアンインストールして入れ直した（保持中のビルドが参照する `github-app` のGitCredentialは削除できないため）。連携のURLは10分で切れる。
- 不具合（このADRの決定の外）: `ssh-key` のGitCredentialは、cloneのステップが `No user exists for uid 1000` で失敗した（未修正）。
