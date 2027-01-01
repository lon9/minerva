# ADR-0084: Gitソース: 認証情報・コミット固定・webhookによる自動ビルド・レジストリキャッシュ

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

`Build.spec.source.git`は`{url, ref}`だけで（[application-execution-design.md](../design/application-execution-design.md) 3.3）、実用に必要な次が未定義だった。

- privateリポジトリの認証情報の保管場所と、Build Podへの渡し方。BuildのPodはgVisor必須で実行され（[ADR-0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md)）、push資格情報は専用コンテナに隔離済み（[ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md)）。Git認証情報も同じ考え方で扱う必要がある
- `ref`がブランチ名だと、同じBuildを再実行しても同じソースになるとは限らず、ReleaseからBuildの元ソースを辿れない
- pushを契機とした自動ビルド。公開エンドポイントを増やすため、攻撃面と誤pushによる本番変更の事故を抑える必要がある
- ビルドキャッシュ。永続ボリュームはEnvironmentのQuotaで0に固定している（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）ため、PVCベースのキャッシュは使えない

省リソース方針（使用リソース最小化を前提にコスパを最大化する）に沿い、新規のコンポーネントは増やさず、既存のレジストリ・Application Serviceに寄せる。

## Decision

### 1. 認証情報: `GitCredential`（Projectスコープ）

- 種別は2つ: HTTPSトークン（ユーザー名＋トークン）とSSHデプロイキー。GitHub App等のインストール型認証は対象外
- メタデータ（名前・種別・対象ホスト）は`GitCredential` CRDに持ち、秘密値は同じNamespaceのK8s Secretに置く（[ADR-0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)と同じくetcdの保存時暗号化が前提）。`Build.spec.source.git.credentialRef`は`GitCredential`のIDだけを持ち、秘密値はBuild CRDに現れない
- `build-controller`はBuild作成時に、秘密値をBuildのNamespaceへBuildをownerとする一時Secretとして複製し、Build削除で消す。マウント先は**clone用のinitContainerだけ**とし、ビルドコンテナ・pushコンテナには渡さない
- HTTPSトークンはURLに埋め込まず、`GIT_ASKPASS`用の一時ファイルで渡す。ログにトークンが出ないようマスクする。SSHは`StrictHostKeyChecking=yes`とし、`GitCredential`に固定したホスト鍵（github.com/gitlab.comは同梱の既知鍵）と照合する（初回接続での自動受け入れはしない）
- URLのスキームは`https`と`ssh`に限定する。宛先がクラスタ内・プライベートアドレスの場合は、Build PodのNetworkPolicy（ADR-0081）が通信を拒否する
- サブモジュールは既定で取得しない。Git LFSは対象外

### 2. コミットの固定

- cloneは`--depth 1`とし、`ref`（ブランチ・タグ・SHA）を解決したコミットSHAを`Build.status.resolvedCommit`に記録する。ReleaseからはBuild経由で元のコミットを辿れる
- 再ビルドは、新しいBuildを作る操作とする（既存Buildの再実行はしない）。同じコミットを再現したい場合は`ref`にSHAを指定する

### 3. webhookによる自動ビルド（デプロイは手動）

- Applicationに`spec.autoBuild: {enabled, branch, credentialRef?}`を追加する。有効時、pushを受けると`branch`に一致する場合だけBuildを作る
- 受信は`services/application`の別プロセス`cmd/application-webhook`で行う。Traefikで、コンソール・APIと同じ運用ドメインの専用パス（`/webhooks/git/<cluster_id>/<application_id>`。2026-12-23にクラスタIDを追加。認証前の口が全クラスタへ問い合わせないようにするため、CF-22）を公開し、レート制限とボディ上限（既定1MiB）を掛ける。テナント向け`apps` entryPoint（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）には載せない
- 認証はApplicationごとのwebhookシークレットによる署名検証（GitHubは`X-Hub-Signature-256`のHMAC、GitLabは`X-Gitlab-Token`の定数時間比較）。シークレットはApplication Serviceが生成し、作成時に1度だけ返す。ローテーションはRPCで行う。JWTによるAuthNは使わない
- 受信後の処理は、署名検証→ブランチ照合→重複判定→`CreateBuild`の順。重複判定のキーは`(application_id, コミットSHA)`で、同じコミットのBuildが`Pending`/`Running`/`Succeeded`で存在すればスキップする。失敗・中止した同じコミットのBuildより後に、別のコミットがwebhookでBuildされている場合もスキップする（署名済みの配信の再送で古いコミットが上書きしないため。2026-12-24。意図して戻すときは手動でBuildする）。上限超過は[ADR-0083](0083-release-build-retention-gc-and-build-limits.md)の`RESOURCE_EXHAUSTED`に従い、webhookは429を返して送信元の再送に任せる
- `CreateBuild`はwebhookプロセスの信頼済みシステムサービスとして呼び、監査ログ（[ADR-0048](0048-audit-log-ingest-without-broker.md)のingest経路）に`trigger=webhook`・コミットSHAを残す
- Build成功後は、Applicationの最新のReleaseの`spec.container`と`ConfigRevision`参照を引き継ぎ、`buildRef`だけを差し替えたReleaseを作る。ReleaseがないApplicationはBuildまでで止め、初回のReleaseは手動で作る
- `activeReleaseRef`の切り替え（本番反映）は、`Environment.spec.autoActivate`（既定`false`）が`true`のEnvironmentだけ自動で行う。既定では、ReleaseをCLI/SDK/Consoleから手動で切り替える。切り替え後のロールアウトはFlaggerのcanary（[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）に従う

### 4. ビルドキャッシュ

- PVCは使わない。キャッシュはレジストリ上の**専用リポジトリ**（`app-cache/<application_id>`）に置く。ADR-0069の資格情報分離を保つため、**ビルドコンテナ（テナントのコードが動く）にはレジストリの書き込み資格情報を渡さない**（実機検証で、Buildpacks・Kanikoともに渡した資格情報がテナントのコードから読めると確認した。[スパイク計画](../spikes/application-execution-spike-plan.md)の項目11）
- **Buildpacks**: Pod内で `restore`（initContainer、匿名read、キャッシュのtarを`/cache`へ展開）→ `creator`（initContainer、`-cache-dir=/cache`、資格情報なし）→ `save`（最終コンテナ、push用の資格情報を持つ、`/cache`をtarにして固定タグ`cache`で上書きpush）の順に実行する。1Applicationにつき1タグで、増え続けない。展開は`--no-same-owner`とし、絶対パス・`..`を拒否する
- **Kaniko**: レイヤーキャッシュ（`--cache-repo`）は**見送る（2026-09-30決定、lon9）**。書き込み資格情報なしでは開始時に失敗し、渡すとテナントの`RUN`から読める。Kanikoは`RUN`ごとに別タグ（レイヤーのハッシュ）で保存するため、固定タグの上書きにもならず増え続ける。高速化が必要になった時点で、Application単位のキャッシュ専用資格情報を別ADRで検討する
- レジストリ（zot）は`http.compat: ["docker2s2"]`を必須とする（Kanikoを含むDocker形式のイメージ/キャッシュを受け付けるため）

## Alternatives Considered

### Alternative 1: PVCによるビルドキャッシュ
- **Pros**: ビルドが高速で、レジストリ通信が減る
- **Cons**: ADR-0081でPVCのQuotaを0に固定しており、Environmentごとの永続領域と後始末が要る。Build Podが消えても領域が残る
- **Why not**: 省リソース方針と、Quota・GCの設計に反する

### Alternative 2: GitHub App連携
- **Pros**: 権限が細かく、リポジトリごとのトークン管理が不要。PRやステータスの連携も扱える
- **Cons**: 外部サービスへの依存とインストールのフローが増える。セルフホストのGitLab/Giteaには使えない
- **Why not**: 汎用のトークン・SSH鍵とHMAC webhookで足りる。必要になった時点で別ADRで追加する（[ADR-0121](0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md)で追加）

### Alternative 3: pushで本番反映まで自動
- **Pros**: 運用が最短になる
- **Cons**: 誤pushが本番に届く。canaryが安全網になるが、既定でオンにする根拠が薄い
- **Why not**: `Environment.spec.autoActivate`で明示的にオンにできれば足りる

### Alternative 4: ブランチ名のままcloneし、コミットを記録しない
- **Pros**: 実装が最も単純
- **Cons**: Buildの再現性がなく、Releaseから元のソースを辿れない
- **Why not**: `resolvedCommit`の記録は低コストで、監査・ロールバックの説明に必要

## Consequences

### Positive
- Git認証情報の秘密値がBuild CRDに現れず、ビルドコンテナに渡らない
- Buildがコミット単位で再現でき、webhookの重複はコミットで冪等になる
- 新規のストレージ・常駐コンポーネントを増やさない（webhook受信プロセス1つのみ）

### Negative
- レジストリ経由のキャッシュは、PVCより遅い
- `cmd/application-webhook`という公開エンドポイントが1つ増える
- 一時Secretの複製と削除の経路が増える

### Risks
- webhook送信元の署名検証の漏れは、無関係なBuildの作成につながる。署名検証を必須とし、失敗時は本文を処理しない。レート制限とボディ上限で被害を抑える
- キャッシュの資格情報分離は実機で検証した（2026-09-30、項目11）。Buildpacksはinit/最終コンテナ方式で両立する。Kanikoは両立しないためレイヤーキャッシュを見送る。キャッシュは毎回全体をtarで上げ下げするため、サイズが大きいアプリでは転送時間が延びる（数GB級は未検証）
- 大きなリポジトリのcloneがBuildのタイムアウト（ADR-0083、既定30分）に収まらない可能性がある。`--depth 1`で緩和する

## Addendum (2026-10-03): BuildKitのビルドキャッシュ（暫定、スパイク項目14で検証）

[ADR-0091](0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)でDockerfileビルドはKanikoからrootless BuildKitに置き換わったため、Decision 4の「Kaniko」の項は、次のBuildKit版に読み替える。Buildpacksの方式（検証済み）は変えない。

- **方式**: Buildpacksと同じ、資格情報を持たない`restore`と、資格情報を持つ`save`の構成にする。BuildKitの`type=local`のキャッシュを使い、ビルドコンテナにレジストリの資格情報は渡さない（ADR-0069）
  1. `restore`（initContainer）: `app-cache/<application_id>:cache`を取得し、`/cache-in`へ展開する（`--no-same-owner`、絶対パス・`..`を拒否）
  2. `build`（BuildKit）: `--import-cache type=local,src=/cache-in`、`--export-cache type=local,dest=/cache-out,mode=max`。資格情報なし
  3. `push`（既存のpushコンテナ）: イメージのpushに加えて、`/cache-out`をtarにして固定タグ`cache`で上書きpushする
- **`mode=max`**: 多段ビルドの中間ステージもキャッシュする。入力と出力のディレクトリは分け、古いブロブが蓄積しないようにする（要検証）
- **`restore`の認証**: `app-cache/<application_id>`だけに読める**短命の読み取り専用トークン**を、`restore`コンテナのみにマウントする（ADR-0073のトークン認証、匿名読み取りには頼らない）。`app-cache/**`はプラットフォーム内部だけが読み書きでき、テナント自身のトークンでは触れない
- **保存の条件**: ビルドが成功したときだけ保存する（v1）。サイズが`BUILD_CACHE_MAX_BYTES`（既定2GiB）を超えたら保存を見送り、Buildのconditionに警告を出す
- **後始末**: Application削除時に、build-controllerが`app-cache/<application_id>`を削除する。1Applicationにつき1タグなので、それ以外の掃除は不要
- **退けた案**: `type=registry`でキャッシュ専用の資格情報をビルドコンテナに渡す（Kanikoの検証で、テナントのコードから読めると確認済み）。`type=inline`（`mode=min`のみで多段ビルドに効かない）
- **未検証**: [スパイク計画](../spikes/application-execution-spike-plan.md)の項目14。失敗した場合は、「BuildKitのキャッシュは見送る」に倒す（ADR全体は覆らない）

## Addendum (2026-10-20): Gitソースのサブディレクトリ指定（`context_dir`）

モノレポのサブディレクトリをビルドできるよう、`GitSource`と`AutoBuildSpec`に任意の`context_dir`（空＝リポジトリルート）を追加した。

- 検証: 空、または`/`区切りの相対パス。先頭・末尾の`/`、空・`.`・`..`セグメント、バックスラッシュ、空白、`-`始まりのセグメントを拒否（255文字以内）。サービス（`TriggerBuild`/`UpdateApplication`）と`NewPod`の両方で検証する。
- クローン後に`cd "$dir/$ctx" && pwd -P`で実体パスを解決し、クローン外を指すシンボリックリンクと存在しないディレクトリは失敗させる（名前検査では見えないため）。
- BuildKitは`context`と`dockerfile`の両方を`/workspace/src/<context_dir>`にし、Buildpacksは`creator -app=`にそのパスを渡す。Dockerfileの場所は既定で`<context_dir>/Dockerfile`（下の`dockerfile_path`で変えられる）。
- webhookのBuildは`autoBuild.contextDir`を引き継ぐ。CLIは`--git-context-dir`（`builds trigger`・`functions deploy`・`applications update`）、Consoleは各フォームの「Context directory」。

## Addendum (2026-10-20): Dockerfileの個別パス指定（`dockerfile_path`）

`GitSource`と`AutoBuildSpec`に任意の`dockerfile_path`（CRDは`dockerfilePath`）を追加した。空なら従来どおり`<context_dir>/Dockerfile`。

- **基準はリポジトリルート**（`context_dir`ではない）。`context_dir: services/api`のまま`deploy/Dockerfile.api`のようにコンテキストの外のDockerfileを指せる。`context_dir`と同じ検証（相対パス、`.`・`..`・空セグメント・バックスラッシュ・空白・カンマ・`-`始まりを拒否、255文字以内）をサービスと`NewPod`の両方で行う。
- **BuildKitのみ**。Buildpacksは読まないため、`builder`が`buildkit`でなければ`TriggerBuild`／`UpdateApplication`で`INVALID_ARGUMENT`（自動ビルドは`builder`省略＝Buildpacksも対象）。Functionは常にBuildpacksなので`functions deploy`・Functionフォームには出さない。
- BuildKitには`--local dockerfile=<Dockerfileのディレクトリ>`と`--opt filename=<ファイル名>`の別引数で渡す（値を連結して1つの文字列にしない）。`dockerfile_path`が空のときは`--opt`を付けない。
- クローン後、Dockerfileが**通常ファイルで、シンボリックリンクではなく、親ディレクトリの実体がクローン内にある**ことを検査し、満たさなければBuildを失敗させる（存在しないパスも同様）。
- webhookのBuildは`autoBuild.dockerfilePath`を引き継ぐ。CLIは`--git-dockerfile`（`builds trigger`・`applications update`）、Consoleは`builder`がBuildKitのときだけ「Dockerfile path」を表示する。
