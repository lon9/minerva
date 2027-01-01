# WebUIからの作成（manifestサービス）実装TODO

決定は[ADR-0179](../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)（accepted）。差分と適用のエンジンは[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)の`sdk/go/manifest`。

進め方: 各Phaseは先にテストを書く（RED）。各RPCは**認可拒否のテストを最初に**書く。互換性の維持は不要（pre-release）。protoを変えるコミットでは、3言語のSDKも合わせる（`AGENTS.md`）。

順番の理由: テンプレートは、本文を適用する経路の上に作る。Phase 1だけで「貼り付けたYAMLを画面から適用する」が使える。

## Phase 0: 確認と決定（2026-12-22完了）

- [x] デプロイ単位: 独立したバイナリ`manifest-admin`。実測（Kind、無負荷）: Goのサービスは約30〜77MB、イメージは圧縮で13〜40MB
- [x] Projectごとの有効化: 有効化制（`OPT_IN`）。判定は入口の権限`manifest.apply`の権限チェックで働く（2026-12-23に常時有効へ変更。下の「常時有効化と後始末の宛先」）
- [x] サーバーストリーミング: connect-webのクライアント（Node）から、port-forward→Traefik（ForwardAuth）越しの`WatchNotifications`で、40秒離れた2件が発生の1〜2秒後にそれぞれ届いた。サーバーはconnect-go v2のイメージ。ブラウザでの逐次表示は後で確認した（下の「Kindの確認（画面）」。長い無通信はブラウザでは試していない）。本番の経路（LoadBalancer等）は未確認。無通信は512秒続けても切られず、900秒でクライアント側の上限により終わった（トークンの寿命10分を過ぎても切れない）。本番の経路は別なので、進捗の送信は省かない。レスポンスヘッダーは最初のメッセージと一緒に届くので、開始直後に1件送る
- [x] トークンの残りが短いとき: Consoleが適用の直前に更新し、サーバーは残り約3分未満なら次のリソースの前で止める
- [x] 公開ゲートウェイ経由の書き込み: `gatewayBackends`と同じ固定トークンの接続で、`Apply`（Environment、Topic、Application）と`Release`（外部イメージのBuild待ちを含む）が通った（実行はホストから）。:8000はNetworkPolicy上どのPodからも受ける。Pod内からの書き込みは、後でクラスタ内の`manifest-admin`からの適用で確認した（下の「Kindの確認（クラスタ内）」）。レート制限は利用者ごと。`web`のApplicationの`release`には`release.container.port`が要る
- [x] ADR-0179をacceptedにする（途中で止まった後は、再`plan`して適用する形に直した）

## Phase 1: 貼り付けたマニフェストを画面から適用する（A）

### SDK
- [x] `sdk/go/manifest`の`Apply`に、1件終わるごとの通知を足す
- [x] 展開後のマニフェストと差分の項目から、`plan`のハッシュを作る関数。テスト: 同じ入力は同じ値、ライブの差分が変われば違う値、Secretの有無と版の有無では変わらない
- [x] `plan`が、未有効のサービスと、版の無いSecretを一覧で返せるようにする
- [x] `plan`で、`web`のApplicationの`release`に`container.port`が無いことを検出する（今は他のリソースを作った後に`apply`が失敗する）

### サーバー
- [x] `ServiceOperatorService`で常時有効（`ALWAYS_ON`）のサービスとして登録する（当初は`OPT_IN`）
- [x] protoの`paas.manifest.v1`: `PlanManifest`、`ApplyManifest`（サーバーストリーミング）。`buf generate`、3言語のSDKまたは`sdk/testdata/rpc-coverage.json`の除外（理由付き）
- [x] 権限`manifest.apply`の追加（`DescribeCatalog`、`seed-iam-permissions`）と、含める事前定義ロールの決定。テスト: 権限の無い利用者は、有効かどうかに関係なく`PERMISSION_DENIED`
- [x] 認可: 利用者のトークンをそのまま転送し、リソースの認可は各サービスに任せる。トークンをログ、トレース属性、エラーに出さないテスト
- [x] 入力の上限（本文の大きさ、リソースの数）と、`plan`／`apply`の同時実行数の上限
- [x] `PlanManifest`: リクエストの`project_id`を`Scope`として強制し、本文の`metadata.project`で別のProjectを指せないテスト
- [x] `ApplyManifest`: ハッシュが違えば何も書かずに`ABORTED`。置換と`prune`は拒否。管理元の印は`console`。開始直後と待ちの間も進捗を送る。トークンの残りが約3分未満なら、次のリソースを始めずに止めるテスト
- [x] MCPの注釈（`ApplyManifest`をMCPに出すかも決める）

### 配布と開発環境
- [x] `cmd/`、Makefileの`FEATURES`、Procfile、`.air`、`.env.example`、dev-bootstrap
- [x] Helm chart、Traefikの経路、Kind stack
- [x] `docs/guides/rpc-reference.md`などの生成ドキュメント、`docs/design/`の設計書

### Web Console
- [x] 入力、差分と展開後のマニフェストの表示、適用、1件ごとの進捗（`/o/:org/p/:project/manifests`。本文の適用では展開が無いので、入力欄がそのまま展開後のマニフェストになる。テンプレートの展開結果の表示はPhase 2）
- [x] 未有効のサービスの有効化、版の無いSecretの入力（`CreateSecret`、`AddSecretVersion`の後に`ApplyManifest`）
- [x] AI設計の画面に「この内容を適用」を足す。適用ボタンを置かない前提の説明コメント、`applyHint`の文言、テストを直す
- [x] `manifest`が無い構成では、画面に入口を出さない（`ListAvailableServices`の`always_on_services`で判定する）
- [x] 適用の直前にトークンを更新する（事前更新の余裕は30秒なので、強制的に更新する）。途中で止まったら再`plan`に戻す

### 確認
- [x] Kind stackで通す: 貼り付けたYAMLの適用、確認後に状態を変えると`ABORTED`、権限の無い利用者は拒否、途中で切った後、再`plan`して適用すると収束
- [x] 画面から作ったリソースが、CLIの`apply --prune`（既定のmanager）の削除候補にならない
- [x] `security-reviewer`のレビュー（Phase 1。指摘6件は修正済み: aliasの展開、利用者ごとの同時実行と`plan`の時間制限、ハッシュにConfigのリビジョン、`environment`の上書き、Secretの版の競合、不要なTraefikの内部許可。Phase 3でProjectの参照に内部entryPointを使うようになったので、`manifest`の許可は要る）

Kindの確認（2026-12-22）:

- クラスタ内の`manifest-admin`: デプロイと起動、`PlanManifest`がトークン無しで401、権限カタログを取り込む前は`PERMISSION_DENIED`。
- ホストで動かした`ManifestService`（入口の`manifest.apply`の権限チェックだけを差し替え、読み書きは利用者CLIのトークンでKindのゲートウェイ経由）: 新しいEnvironment、Topic、Secret、Config、`release`付きのApplicationの適用。未有効のサービスと値の無いSecretの表示。有効化とSecretの値の追加の前後で`plan`のハッシュは同じ。2件の後にストリームを切り、再`plan`して適用すると収束。確認後に別の経路でTopicを作ると`ABORTED`で何も書かない（削除中のリソースは下の既知のギャップ）。CLIの`apply --prune`の削除候補に、管理元`console`のリソースは出ない。
- クラスタ内の`manifest-admin`経由の適用と権限は「Kindの確認（クラスタ内）」、画面の操作は「Kindの確認（画面）」で確認した。

Operatorでの登録手順（`tmp/bin/minerva-operator --profile kind`。`bootstrap.sh`でもよいが`stack.sh up`を再実行するので、クラスタを作った時と同じ`DEV_*`が必要）:

1. `auth login`
2. `service-accounts create --name=manifest-service`（テンプレートのある版では監査の送信に使うので、発行された資格情報をSecret `manifest-admin-hydra-client`に入れる。`bootstrap.sh`は自動で入れる）
3. `trusted-system-services register --service-account=<id> --service-name=manifest --service-group=manifest --operator-endpoint=manifest-operator.traefik.svc.cluster.local:8001`
4. `trusted-system-services init-catalog --service-name=manifest`
常時有効なので、Projectでの有効化は要らない。

既知のギャップ:

- [x] 削除中のリソースを`plan`が「変更なし」と扱っていた。`status.phase`が`DELETING`なら、`plan`と`apply`は何も書かずに失敗する（サービスは`FAILED_PRECONDITION`、CLIも同じ）。Kindで確認した（2026-12-22、サービスはホスト実行。削除の直後は`FAILED_PRECONDITION`、消えた後は「作成」）。

## Phase 2: Project内テンプレート（B）

- [x] 展開の関数: 文字列の値の中の`${名前}`だけを置換する。テスト: キーは置換しない、入力値でリソースや項目が増えない、整数と真偽は値全体のみ、未定義と未指定のパラメータはエラー、`metadata.project`を持つテンプレートは拒否
- [x] `db/`のマイグレーションとrepo: テンプレート、不変の版
- [x] 権限`manifest.template.*`の追加（参照はReader、作成と削除はWriter。カタログは`init-catalog`で取り込む）
- [x] 作成、版の追加、一覧、取得、削除のRPC。`PlanManifest`／`ApplyManifest`がテンプレートの指定を受ける。管理元の印は`template-<テンプレートID>`
- [x] Project削除の後始末（`ServiceOperatorService`と`OnProjectDeleted`。冪等）
- [x] テンプレートがあるProjectで`manifest`を無効にした場合の扱い: 他の有効化制のサービスと同じく残す（特別な扱いはしない。下の既知のギャップ）
- [x] 監査の記録（`source_service`は`manifest`）
- [x] Console: 一覧、パラメータの入力、「テンプレートとして保存」、削除。版の追加はCLI
- [x] CLI（`minerva templates`。登録と版の追加を、ファイルと`export`の出力から行う）
- [x] Kind stackで通す（クラスタ内の`manifest-admin`で）。画面の操作は下
  - 確認済み（2026-12-22。`manifest`サーバーをホストで動かし、入口の権限チェックは常に許可に差し替え。DBは使い捨てのPostgresに`manifest-admin migrate`、リソースは利用者CLIのトークンでKindのゲートウェイ経由）: テンプレートの作成、版の追加、一覧、削除。文字列、整数（`07200`は7200）、真偽、既定値、`$${`の展開。適用でTopicができ、管理元の印が`template-<id>`になる。パラメーターを変えて古いハッシュで適用すると`ABORTED`で何も書かない。版2を足しても版1の展開は変わらない。値でリソースは増えない。本文とテンプレートの同時指定と、別のProjectからの取得と`plan`は拒否。テンプレートを消してもリソースは残る。監査イベントは作られる（送信先はつないでいない）
  - クラスタ内の確認は下の「Kindの確認（クラスタ内）」、画面の操作は「Kindの確認（画面）」

既知のギャップ（Phase 2）:

- [x] 有効化制のサービスを無効にしたままProjectを削除すると後始末が呼ばれなかった。一度でも有効にしたサービスを`project_service_history`に記録し、Project削除、Environment削除、タスク終了の通知先にする（2026-12-23、ADR-0076追記）
- [x] 監査イベントと`manifest.template.*`の権限の実環境での確認（2026-12-22にKindで確認）
- [x] 登録時の本文をマニフェストとして検査していなかった。構造（`kind`と項目名）を常に検査し、すべてのパラメーターに既定値があれば`manifest.Parse`も通す（2026-12-22）。値が決まらないと分からない誤りは`plan`で分かる。`data`など自由な文字列の項目に書いた秘密の値は、検査できず保存される

## Phase 3: 共通テンプレートと組織内公開

### 共通テンプレート
- [x] 運用者向けのサービス（内部のentryPoint、`RequireOperator`）。テナントの経路から呼べないテスト
- [x] Operator ConsoleとOperator CLI
- [x] 一覧と取得が、共通のテンプレートも返す

### 組織内公開
- [x] 公開と取り消しのRPC。テスト: ownerでない公開は拒否、版を足しても公開の版は変わらない、別のOrganizationからは読めない、Organizationの確認ができないときは拒否
- [x] `manifest`を信頼済みシステムサービスに登録し、`CheckMembership`の呼び出し許可（`pkg/caller`）を足す
- [x] Projectの`organization_id`の参照（キャッシュ付き）
- [x] 置き場のProjectを削除したら、公開の記録も消える
- [x] Console: 公開の操作（組織内から読める内容を示す）、一覧で範囲を表示
- [x] Kind stackで通す（2つのOrganizationで分離を確認）
- [x] `security-reviewer`のレビュー（Phase 3。CRITICAL／HIGH／MEDIUMなし。LOWのうち、別Projectに未公開版の追加時刻が見える点と、Helmの必須チェックの漏れは修正。残りは下）

Kindの確認（Phase 3、2026-12-22）:

- 反映: `DEV_PG_TX_POOLER=1 DEV_WORKLOAD_CLUSTERS=minerva-dev-wl2`で`stack.sh up`。`manifest`のDBはマイグレーション版2まで適用され、`manifest-admin`は監査と組織の接続設定ありで起動した。
- 経路: `ManifestPlatformAdminService`は公開側では届かず、内部側は未認証で401。
- その後の確認は下の「Kindの確認（クラスタ内）」。

Kindの確認（クラスタ内、2026-12-22）:

クラスタ内の`manifest-admin`を、RPCを直接呼ぶクライアントと利用者CLI、Operator CLIから操作した。画面の操作は通していない。

- 登録: `bootstrap.sh`全体ではなく、`manifest`の分だけを手で行った（Phase 1の「Operatorでの登録手順」2〜4と、Hydraのclient idの反映）。
- Phase 1: 未有効のProjectは`FAILED_PRECONDITION`。適用、確認後に状態を変えた場合の`ABORTED`、ストリームを途中で切った後の再`plan`と適用での収束を確認した。
- 権限: `scout`のServiceAccountは、`plan`／`apply`、テンプレートの作成、削除、公開を拒否され、一覧と取得だけができた。
- Phase 2: テンプレートの適用と管理元の印、パラメーターを変えた場合の`ABORTED`、削除してもリソースが残ること、監査の配送（成功と拒否）を確認した。
- Phase 3: 公開したテンプレートは同じOrganizationの別のProjectから読めて適用でき、別のOrganizationからは読めない。版を足しても公開の版は変わらず、取り消すと読めなくなる。共通テンプレートは両方のOrganizationで使え、利用者は削除できない。
- Project削除: 削除を依頼したProjectからの公開は`FAILED_PRECONDITION`。公開済みのものは猶予期間中は残る。開発DBで猶予期間を過ぎたことにすると、`manifest`の後始末が`DONE`になり、テンプレートと公開の記録が消えた。
- 見つけて直した不具合: Kindの`traefik`の内部entryPointが`manifest`を受け付けず、テンプレートの一覧が`UNAVAILABLE`になった（ホスト実行の確認では出ない）。
- 画面の操作は次の節。

Kindの確認（画面、2026-12-22）:

自動操作のChromium（GoogleのログインはできないのでGitHubでログイン）から、使い捨てのProjectで操作した。

- Tenant Console: 未有効の案内と、差分の画面からのサービスの有効化。適用直前のトークン更新と、結果の逐次表示。`release`付きのApplicationが有効化されてPodが動いた。確認後に別の経路で状態を変えると、何も書かずに止まる。Secretの値の入力と適用。テンプレートの保存（登録時の検査のエラー表示を含む）、利用、公開、取り消し、削除、説明の改行。
- Operator Console: 共通テンプレートの登録、表示、削除。Kindには配備していないので、開発サーバーをKindに向けた（Hydraのクライアント、`iam-admin`の`IAM_ADMIN_OPERATOR_CONSOLE_*`、`VITE_HYDRA_ISSUER`を一時的に設定）。
- 直した不具合: 入力を変えても前の実行結果が残り、サーバーのメッセージと案内文がつながって表示されていた。
- AI設計の画面の「この内容を適用」と、別のOrganizationからの公開テンプレートの見え方は、後で画面で確認した（下の「Kindの確認（残りの画面）」）。
- サービスを有効化した直後は、認可のキャッシュのため「有効になっていません」が出ることがあった。2026-12-22にKindで5つのサービスを1回ずつ、CLIの一覧呼び出しで測ると、反映まで3.9〜5.4秒だった（以前ここに書いた約40秒は、この測定では再現しなかった）。Consoleの有効化（マニフェストとServicesの画面）は、CLIの`services enable`と同じく7秒待つ。Kindの画面でも確認した（2026-12-23、下の「呼び出し回数の削減と画面」）。値の無いSecretの警告がConsoleでも`minerva secrets versions add`を案内していた点も直した（コマンドはCLIの`plan`と`apply`だけが表示する）。

既知のギャップ（Phase 3）:

- [ ] 無効化された利用者でも、Organizationのownerとして公開を取り消せる（この経路はIAMの権限チェックを通らない。アクセストークンの寿命内に限る。ADR-0139の範囲）。直さないと決めた（2026-12-22）
- [x] 削除待ちや後始末中のProjectからは公開できない（`FAILED_PRECONDITION`）。`manifest.template.get`はReaderの権限で残り、後始末中はIAMが権限を絞らないので、`GetProjectState`（`deleting`を追加し、呼び出し元に`manifest`を足した）で確かめる。単体テストのほか、削除を依頼したProjectからの公開の拒否をKindで確認した
- [x] `manifest`を無効にしてから持ち主のProjectを削除すると、公開が残った。`manifest`を常時有効にして解消した（2026-12-23）

## 実際のアプリをテンプレートにするのに足りないもの

[agent-orchestrator](../design/agent-orchestrator-design.md)を手作業で展開して分かったもの（同設計書9章）。下の項目はすべて対応した（作らないと決めたものを含む）。

- [x] IAMの種類（ServiceAccount、カスタムロール、RoleBinding、Workload Identityの紐づけ）をマニフェストで扱う（[ADR-0180](../adr/0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md)、2026-12-22）。付与の相手は同じマニフェストで宣言したものだけ。適用者の権限を超える付与はサーバーが拒否し、`plan`の警告に付く権限を出す。AI設計では扱わない
- [x] 必要なサービスの有効化（Phase 1の「未有効のサービスの有効化」で足りるか確かめる）: 足りない。案内はマニフェストの種類から決めるので、実行時に使う`workspace`と、イメージを置く`registry`（そのProjectでビルドするなら`storage`も）は出ない。テンプレートの説明欄に書くことにした
- [x] 別のProjectから取れる、digest指定のイメージの配り方: 新しい仕組みは作らないと決めた（2026-12-22）。組織内のテンプレートは、イメージの持ち主のProjectが、使う側のProjectごとに共有する（[ADR-0132](../adr/0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md) 7節、digest指定のみ）。共有はProject単位で、持ち主のProjectの全リポジトリが読めるようになるので、配るイメージは専用のProjectに置く。持ち主のProjectで次を実行する: `minerva iam role-bindings create --project <持ち主> --principal-type project_agent --principal-id <使う側のProjectのid> --role <registry.repositories.pullerのid>`。共通テンプレートは、運用者が許可リストに入れた公開レジストリのイメージを指定する（[ADR-0088](../adr/0088-external-image-allowlist-with-digest-pinning.md)）。自動の共有と、組織全体への公開は作らない
- [x] 適用の後のReleaseの有効化: `apply`（CLI、`manifest`サービス）はReleaseを作った後に有効化する。比較の相手はApplicationが指すReleaseだけで、未有効化のReleaseは使わない（2026-12-22、[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)決定15を改定）
- [x] 秘密の版の指定: 整数のパラメーターで指定する（`apps/agent-orchestrator/deploy/template.yaml`）。版を足したら、パラメーターを変えて適用し直す。自動の追従（`latest`）は作らないと決めた（2026-12-22）。[ADR-0153](../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)の「Releaseを再現できる」を保つためである
- [x] パラメータで足りることの確認: LLMの接続先とモデル、対象のリポジトリ: 足りる。`apps/agent-orchestrator/deploy/template.yaml`をKindに登録して`plan`した（適用とPodの起動は下の「Kindの確認（agent-orchestratorのテンプレートの適用）」。課題を実行するところは未確認）
- [x] テンプレートの説明欄: 外部サービス側の準備と、専用のProject／Environmentで動かすことを示す。両Consoleの入力を複数行にし、一覧、利用時、公開前の表示で改行を保つ。CLIの一覧は1行にまとめ、`get`は説明も出す

Kindの確認（IAMの種類、2026-12-22）:

クラスタ内の`manifest-admin`を、利用者CLIのトークンでRPCから直接呼んだ。`iam-admin`はマイグレーション（000027）を適用して再デプロイした。画面の操作は通していない。

- ServiceAccount、カスタムロール、RoleBinding、`release`付きのApplication、Workload Identityの紐づけを、1つのマニフェストで適用した。`plan`の警告に、付く権限キーと紐づけるワークロードが出た。
- 別のProjectのイメージは、共有前は`release`が`FAILED_PRECONDITION`で止まった。持ち主がProject agentに`registry.repositories.puller`を付けた後、再`plan`して適用すると収束し、Podがイメージを取得した（アプリはConfigが無いので起動後に落ちる）。
- 再`plan`では、作成済みのServiceAccountを再利用し、「既にある」ことと持つ権限が警告に出た。
- 紐づけたKubernetesのServiceAccountのトークンを交換し、付与した`CreateTask`は通り、付与していない`ListApplications`は拒否された。
- 手作業で作ったServiceAccountを指すマニフェストは、CLIの`apply --adopt`でも何も書かずに失敗した。
- この回は未確認だった項目（画面での表示は下の「Kindの確認（残りの画面）」で確認した）: `apps/agent-orchestrator`のテンプレート全体の適用は、下の「Kindの確認（agent-orchestratorのテンプレートの適用）」で確認した。権限の足りない適用者が`manifest`の`apply`を通す場合は、下の「Kindの確認（権限の足りない適用者）」で確認した。
- セキュリティレビュー（`security-reviewer`、2026-12-22）のHIGH 2件（既存のRoleBindingがあると付く権限が`plan`に出ない、`permissionKeys`の無い`Role`が「権限なし」に見える）と、CLIが確認後の付与の変化を見ない点、名前の制御文字は修正した。残りはADR-0180のRisks。

既知のギャップ（IAMの種類）:

- [x] 既にあるApplicationに`release`するマニフェストは、そのApplicationの今のWorkload Identityを引き継ぐことが`plan`に出なかった。ServiceAccountと持つRoleを警告に出し、確認後に変わると適用しない（2026-12-22、ADR-0180 Risks）。IAMの読み取り権限が無い適用者（組み込みのWriterを含む）には「確認できない」と出る
- [x] Jobの`buildId`、`container`、`configRef`の更新も同じく引き継ぐが、`plan`に出なかった。`release`と同じく、ServiceAccountと持つRoleを警告に出し、確認後に変わると適用しない（2026-12-22）
- [x] 紐づけ済みのワークロードを別のServiceAccountに紐づけようとすると、適用の途中で失敗した。`plan`が何も書かずに失敗するようにした（2026-12-22）
- [x] グループ経由の権限が`plan`に出なかった。`iam-admin`に`ListServiceAccountPermissions`を足し、IAMの実効権限を出す（2026-12-22）。グループは自分でたどらない。呼び出しはServiceAccount1つにつき1回（場面ごとに呼ぶので、同じServiceAccountで複数回のことはある）
- [ ] 他のProjectのRoleBindingで持つ権限は、`plan`に出ない（ADR-0180 Risks）。今回は直さないと決めた

Kindの確認（残りの画面、2026-12-22）:

使い捨てのProjectで、CLIと、GitHubでログインした自動操作のChromiumから操作した。

- IAMの4種類を含むマニフェストの`plan`の警告（付く権限キーと紐づけるワークロード）が画面に出た（`plan`のみで、適用はしていない）。
- IAMの種類の無いマニフェストで`release`を変えると、紐づいたServiceAccountと持つRoleが`plan`（CLIと画面）に出た。確認後にRoleの権限を増やすと、何も書かずに止まり、再`plan`して適用すると収束した。
- 組み込みのWriterだけを持つServiceAccountは、IAMの読み取りが`PERMISSION_DENIED`になり、`plan`は「確認できない」という警告で成功した（SDKの`BuildPlan`を直接呼んで確認。OrganizationのメンバーでないServiceAccountはProjectの一覧が空になり、CLIと`manifest`サービスの`plan`はProjectの解決で失敗する。以前からの挙動）。
- 公開テンプレートは、同じOrganizationの別のProjectでは一覧に出て、別のOrganizationのProjectでは出なかった。
- AI設計の「この内容を適用」は、サービスの有効化を経て適用まで通った。適用ボタンがあるのに「適用はされません。CLIで適用してください」と出る説明文は直した。

Kindの確認（Jobと紐づけ済み、2026-12-22）:

再デプロイしたクラスタ内の`manifest-admin`を、利用者CLIのトークンでRPCから直接呼んだ。画面の操作は通していない。

- ServiceAccount、カスタムロール、RoleBinding、外部イメージのBuildを使うJob、紐づけを、1つのマニフェストで適用した。
- Jobの引数を変える`plan`に、紐づいたServiceAccountと持つRoleが出た。確認後にRoleの権限を増やすと`ABORTED`で何も書かず、再`plan`して適用すると収束した。
- 同じJobを別のServiceAccountに紐づけるマニフェストは、`plan`が失敗した。

Kindの確認（グループ経由の権限、2026-12-22）:

使い捨てのProjectで、ServiceAccountに直接1つのRoleを付け、グループにも別のRoleを付けた。

- CLIの`plan`と、クラスタ内の`manifest-admin`の`PlanManifest`で、グループ経由の権限キーが出た。有効化していないサービスの分も出て、有効化の前後で表示は変わらない。
- 確認後にグループへRoleを足すと、`ApplyManifest`は`ABORTED`で何も書かない。
- 見つけて直した不具合: サービス側のFinderのラッパーが新しい読み取りを中継せず、IAMの種類を含むマニフェストの`plan`がすべて失敗した。
- CLIの`plan`（5リソース）は約0.07秒だった。グループや権限が多い場合は測っていない。

Kindの確認（呼び出し回数の削減と画面、2026-12-23）:

- 委任チェック（Roleの付与、作成、更新、グループへの追加）は、権限キーごとの`CheckPermission`をやめ、呼び出し元の実効権限を1回読む。`strategos`の付与は、CLIで中央値97ミリ秒から32ミリ秒（各5回）。
- `plan`の紐づけ確認は、ServiceAccountごとではなく、Project全体の紐づけを1回読む（`ListWorkloadIdentityBindings`の`service_account_id`を省略可にした）。ServiceAccountが約30個のProjectで、`plan`は0.12秒から0.04秒。紐づけ済みのワークロードの付け替えは、引き続き`plan`が拒否する。
- 権限の足りない利用者の委任が拒否されることは、この時点では単体テストでの確認だけ。Kindでは下の「Kindの確認（委任の拒否）」で確認した。
- 画面: 未有効のサービスを有効化すると「受け付け開始を待っています」が出る。マニフェスト画面（`pubsub`）は待った後に差分が取り直され、適用が成功した。Services画面（`kv`）はボタンが「Disable kv」に変わり、続けて開いたKVの画面の一覧取得（`ListKVStores`）が成功した。
- 呼び出し回数の既知の残り: `plan`はリソース1つごとに同じ種類の一覧を読み直す（`ClientFinder.Find`）。今回は直さない。

Kindの確認（委任の拒否、2026-12-23）:

使い捨てのProjectで、`kv.get`とIAMの操作の権限だけを持ち、`kv.create`を持たないServiceAccountから、`iam-admin`をCLIで呼んだ（`manifest`の`plan`／`apply`は通していない）。

- 拒否: `kv.create`を含むカスタムロールの作成と更新、そのロールの付与、そのロールを持つグループへのメンバー追加。4件とも、足りない`kv.create`を示して`PERMISSION_DENIED`になった。作成、付与、メンバー追加では何も作られなかった（この回は更新の拒否の後の状態を確かめていない。下の「Kindの確認（権限の足りない適用者）」では、`manifest`経由の更新が拒否された後も権限キーは変わらなかった）。
- 許可: 同じ4つの操作を`kv.get`だけのロールで行うと成功した。

Kindの確認（権限の足りない適用者、2026-12-23）:

使い捨てのProjectで、`manifest.apply`、必要な読み取り、IAMの作成と付与、`kv.get`を持ち、`kv.create`を持たないServiceAccountから、クラスタ内の`manifest-admin`をRPCで直接呼んだ。`plan`がProjectを解決できるように、ServiceAccountはOrganizationの`member`にした（確認後に外した）。画面の操作は通していない。

- ServiceAccount、`kv.create`を含むカスタムロール、RoleBindingのマニフェスト: `plan`は付く権限を警告に出して成功する（適用者が持つかは見ない）。`apply`はServiceAccountを作り、ロールの作成が`kv.create`を示す`PERMISSION_DENIED`で失敗し、RoleBindingは実行されない。
- ロールを`kv.get`だけに直して再`plan`して適用すると、ServiceAccountは作り直さずに収束した。
- 作成済みのロールに`kv.create`を足す適用は拒否され、ロールの権限キーは変わらなかった。直して適用すると「変更なし」で収束した。
- 定義済みの`tactician`を付けるRoleBindingは、足りない権限を示して拒否され、作られなかった。
- 途中で止まった後の再`plan`には`iam.workloadidentitybinding.read`が要る。無いと、作成済みのServiceAccountの紐づけを読めず`plan`が失敗する（ADR-0180 Risksのとおり）。`iam.serviceaccount.create`を含む定義済みロール（`iam.serviceaccount.admin`、`strategos`）は両方を持つので、当たるのはカスタムロールだけである。

Kindの確認（agent-orchestratorのテンプレートの適用、2026-12-23）:

使い捨てのProjectに`apps/agent-orchestrator/deploy/template.yaml`を登録し、クラスタ内の`manifest-admin`をRPCで直接呼んで適用した。秘密の値、LLMのモデル、対象のリポジトリはダミーで、Podの起動までを確認した（課題の実行は確認していない）。画面の操作は通していない。

- 準備: イメージは別のProjectのものを、Project agentへの`registry.repositories.puller`で共有した。秘密は画面と同じく、管理元の印を付けて登録してから適用した。秘密の登録の前後で`plan`のハッシュは同じ。
- 未有効のサービスの一覧には`application`、`build`、`config`、`release`、`secret`が出た。`registry`と`workspace`は出ず、テンプレートの説明欄のとおりに手で有効化した。
- RWXが無効な構成では、最初のVolumeで`FAILED_PRECONDITION`になり、残りは実行されない（`plan`では分からない）。
- RWXを一時的に有効にして同じハッシュで適用すると、9件すべてが適用できて収束し、再`plan`はすべて「変更なし」だった。
- 1回目はPodが起動しなかった。KindのRWXのPVが、再起動前のノードのIPをNFSサーバーとして指していて、マウントできなかった（開発環境の問題）。
- 使っていないPVを削除して今のIPで作り直し、別の使い捨てProjectで同じ手順を通すと、9件が適用でき、Podは`1/1 Running`、アプリは`listening`を出し、Applicationは`Available`になった。

## 常時有効化と後始末の宛先（2026-12-23）

`manifest`を常時有効にし、後始末の宛先を「一度でも有効にしたサービス」にした（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)追記）。

- 既存の環境は、`project_service_history`に今有効なサービスを入れてから新しい`project-admin`を動かす。空のままだと、有効なサービスの後始末まで飛ばされる。pre-releaseなので、マイグレーションには入れない。Kindでは手で実行した: `insert into project_service_history (project_id, service_name) select project_id, service_name from project_service_enablements on conflict do nothing`
- `manifest`の登録は`init-catalog --service-name=manifest`で更新する。

Kindの確認（使い捨てのProject、CLIとRPC。画面の操作は通していない）:

- 有効化せずに、テンプレートの作成と`PlanManifest`が通った。
- `kv`にKVStoreを作り、無効化してからEnvironmentを削除すると、NamespaceとKVStoreが消えた（Namespaceは`application`が消すので、`kv`への通知は単体テストでの確認だけ）。
- `secret`にSecretを作り、`secret`と`kv`を無効化してからProjectを削除した。猶予期間を過ぎたことにすると、無効化済みの`secret`と`kv`、`manifest`を含む全タスクが`DONE`になり、Secretとテンプレートの行が消えた。
- `kv`の後始末は全ワークロードクラスタを見るので、wl2が停止している間は再試行になり、起動すると完了した。

## 初版の範囲外

- 置換と`prune`（有効にする前に、適用ごとの管理元の識別子を決める）
- 動いているProjectの構成を丸ごとテンプレートにする操作（`export`がApplicationの`release`を出力しない）
- Gitリポジトリからのテンプレートの取り込み
