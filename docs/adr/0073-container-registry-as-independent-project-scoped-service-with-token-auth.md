# ADR-0073: コンテナレジストリはApplication実行基盤から独立したProjectスコープの汎用サービスとし、IAM連携のトークン認証でユーザーに直接公開する

**Date**: 2026-09-29
**Status**: accepted (Decision 7の`OnProjectDeleted`の発火時点と契約は[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)で置き換え。Decision 4のkubelet pull資格情報の部分とDecision 8は[ADR-0132](0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)で置き換え)
**Deciders**: lon9, Claude

## Context

[ADR-0062](0062-self-hosted-container-registry-zot-on-storage-service.md)は、コンテナレジストリを自前ホストのzotとし、blobバックエンドにStorage Serviceを使うと決めた。ただし認可モデルは「エンドユーザーは直接触れない。pushはビルド実行Podのみ、pullはクラスタ内ネットワーク（kubeletのpull）のみ」に単純化しており、レジストリはApplication/Build/Release専用の内部部品だった。

この結果、次の制約がある。

- ユーザーが任意のイメージを`docker push`/`docker pull`できない。Applicationを作らずにイメージだけ置く、他のクラスタやCIから使う、といった汎用のレジストリ用途を満たせない
- push先が`<application-id>`配下に固定され、`Build.spec.applicationRef`が必須になっている（Buildがレジストリの利用者ではなくApplicationの一部になっている）
- `EnvironmentReconciler`がテナントNamespaceからzotへのegressを塞ぐ（ADR-0062 Risks）ため、EnvironmentReconcilerがレジストリの存在を知っている
- pull資格情報を要求しない設計は、認証なしで到達できる経路が前提になっており、外部公開と両立しない

[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)でStorage ServiceをEnvironmentから独立させた。レジストリも同じ方針で、Application実行基盤から独立して単体で使えるようにする。

## Decision

### 1. レジストリはProjectスコープの独立サービスとし、Storage Serviceへの一方向依存だけを持つ

- Application/Build/Release/Environmentへの依存は持たない。Build・Release・Orchestratorが利用者としてレジストリを使う側に回る
- zotは引き続きStorage Serviceの内部システムバケット（テナントのBucketとは別）をblobバックエンドにする（ADR-0062 Decision 1は有効のまま）
- リポジトリ名は`<project_id>/<repo>`とする。`project_id`（UUID、小文字16進とハイフン）はOCIのリポジトリ名の文字種に収まる。先頭コンポーネントを認可の境界にする
- イメージ参照は`<registry-host>/<project_id>/<repo>@sha256:<digest>`（`Build.status.imageRef`、ダイジェスト固定）

### 2. `registry-admin`（`services/registry`、`cmd/registry-admin`）を新設する。新しいCRDもコントローラプロセスも持たない

- リポジトリはOCIの仕様上、初回pushで暗黙に作られるデータであり、Bucketのように作成・削除のライフサイクルを持つプロビジョニング対象ではない。**中身の正はzot自身**とし、`Repository` CRDは作らない（ADR-0003の「CRDが正」は、プラットフォームが払い出すリソースの望ましい状態についての決定であり、レジストリの中身はStorageのオブジェクトと同じくデータ側にあたる）。独自のPostgresも持たない
- `registry-admin`は次の2つを持つ単一プロセスとする（トークン発行は頻度が低く、IAM Authzのようなホットパスではないため分離しない。YAGNI）
  - **gRPC**: `ListRepositories`/`ListTags`/`DeleteRepository`/`DeleteTag`。`/v2/_catalog`と`tags/list`をzotのadmin資格情報で呼び、`<project_id>/`のプレフィックスで絞り込んで返す
  - **HTTP**: Docker Registry v2のトークン認証エンドポイント（3節）

### 3. 認証・認可はzotのbearer token認証を使い、トークン発行時にIAMのCheckPermissionへ委譲する

zotの`http.auth.bearer`（`realm`/`service`/`cert`）にトークンエンドポイントと署名検証用の証明書を設定する。

1. クライアントは`docker login`または`Authorization: Basic`でトークンエンドポイントを呼ぶ。エンドポイントは資格情報を次のいずれかとして受け付ける
   - ServiceAccount: `client_id`/`client_secret`（HydraのClient Credentials grantで検証する。CI/CD用）
   - Minerva access token: ユーザー名は固定値、パスワードにaccess tokenを渡す（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)/[ADR-0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md)のWorkload Identityで交換したトークン、およびDevice flowで得たトークン）
2. リクエストされたscope（`repository:<project_id>/<repo>:pull,push`）ごとに`pkg/authz`の`CheckPermission`を呼び、許可されたactionだけを含む短命なトークン（既定5分）を`registry-admin`が署名して返す。`<project_id>`のプロジェクトに対する権限がなければ、そのscopeは空のactionで返す（fail-closed）
3. 権限キーは`registry.repositories.read`（pull）・`registry.repositories.write`（push。リポジトリの暗黙作成を含む）・`registry.repositories.delete`（削除）とする。[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md) Decision 3と同じく、writeに削除は含めない
4. **削除はdockerのトークン経由では許可しない**。トークンに含めるactionは`pull`/`push`のみとし、`DeleteRepository`/`DeleteTag`は`registry-admin`のgRPCが`registry.repositories.delete`のCheckPermissionの後にzotのadmin資格情報で実行する。zotのbearer認証でのdeleteアクション対応の差異に依存せず、削除が常にIAMを通る
5. トークン発行は`pkg/auditlog`で記録する（project、repository、要求action、許可action、principal）。docker push/pull自体の個別監査はv1では持たない

### 4. 全経路を認証必須にし、kubelet用の専用pull資格情報を分離する（kubeletのpull資格情報は[ADR-0132](0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)で置き換え）

ADR-0062が前提にしていた「認証なしのクラスタ内pull」は、外部公開と両立しない（zotは1インスタンスで、アクセス経路ごとに認証方式を変える設定を持たない。2インスタンスで同一のS3バックエンドを共有するとGC・書き込みの整合性が保証されない）。

- zotへの全リクエストを認証必須とし、匿名アクセスは許可しない
- kubeletのイメージpullは、クラスタ全体で読み取り専用の1つのpull資格情報を、**ノードのcontainerdのレジストリ設定**に置いて行う。テナントのNamespace（imagePullSecrets等）には置かない。この資格情報はzotの`accessControl`で全リポジトリへの`read`のみを許すユーザー（htpasswd）として定義し、bearer認証と併用する
- `EnvironmentReconciler`がテナントNamespaceからzotへのegressを塞ぐ要件は**廃止**する。認証があるため、テナントPodが自身のProjectの権限でレジストリを使うこと（他テナントのイメージは`CheckPermission`により拒否される）は正当な利用であり、egress遮断はむしろ妨げになる。`EnvironmentReconciler`はレジストリを知らなくなる
- ノードのcontainerd設定への資格情報の配布・ローテーションはminervaの自動化範囲外（インフラ構築側の責務）とし、Helm/ノード構築手順のドキュメントに記載する

### 5. 外部公開はTraefikのIngressRouteで行い、JWT検証のForwardAuthは経由しない

`registry.<domain>`のIngressRoute（TLS終端、レート制限）を設ける。Dockerクライアントは独自のトークンフロー（401 + `WWW-Authenticate`でrealmを案内）を使うため、[ADR-0002](0002-traefik-as-edge-gateway.md)のJWT検証ForwardAuthはこのルートには適用しない。認証はzot自身のbearer検証が担う。

### 6. Buildとレジストリの結合を緩める

- `Build.spec.applicationRef`を任意にし、`spec.destination.repository`（`<repo>`。`<project_id>/`はサーバー側で付与）を追加する。`applicationRef`があり`destination`が省略された場合の既定値は`<application-id>`とする
- Build実行PodのpushコンテナがBuildごとに使う短命な資格情報（[ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md)）は、`build-controller`が3節の標準のトークンエンドポイントから、**当該Buildのリポジトリ1つ、`push`のみ**にscopeを絞って取得し、pushコンテナにだけマウントする。`build-controller`は、Project作成時に自己申告的に付与される事前定義ロール（`registry.repositories.publisher`、`registry.repositories.write`のみを含む）のRoleBinding（[ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)と同じパターン）で権限を得る。信頼済みSAだけが呼べる無条件の発行RPCは設けない
- BuildがEnvironmentのNamespaceで動く（Podを実行するNamespaceが必要）点は変わらない。**Build自体のEnvironmentからの独立は本ADRのスコープ外**

### 7. Project削除のカスケードと、イメージの参照整合性

- `DeleteProject`では、ADR-0072と同型の`OnProjectDeleted(project_id)`フックでレジストリへ通知し、`registry-admin`が当該Projectの全リポジトリを削除する。Bucketと違い猶予期間は設けない（イメージはソースから再ビルドでき、データ本体ではないため）。zotのGCでblobを回収する
- `registry-admin`はRelease/Applicationを知らないため、ReleaseやRollbackが参照しているイメージの削除を検知して拒否することはしない。参照は常にダイジェスト固定で保持され、削除された場合はデプロイ時の`ImagePullBackOff`として表面化する

### 8. マルチクラスタでのkubelet pull資格情報（2026-10-06追記、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)。**[ADR-0132](0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)で置き換え**。以下は置き換え前の決定として残す）

4節の「クラスタ全体で1つの読み取り専用pull資格情報」を、**ワークロードクラスタごとの資格情報**に改める。1つの資格情報を全クラスタのノードに置くと、どこかの1ノードからの漏洩が全テナントの全イメージの読み取りになり、ローテーションも全クラスタ同時の失効になるため。

- **クラスタごとに専用のServiceAccountと信頼済みシステムサービスを登録する**: `service_name`は`registry-kubelet-<cluster_id>`とする（`<cluster_id>`はクラスタ一覧のID。DNS-1035ラベル、ADR-0080）。名前は運用者の登録時に固定されるので、クラスタAの資格情報はクラスタBの名前を名乗れない
- **判定は接頭辞で行う**: `registry-admin`は、`trusted_system_service` claimを持ち`service_name`が`registry-kubelet-`で始まる呼び出しをkubeletのpullとみなし、末尾をクラスタIDとして取り出す。設定`REGISTRY_ADMIN_KUBELET_SERVICE_NAME`は廃止し、接頭辞は固定値とする。パスの有効・無効は`REGISTRY_ADMIN_KUBELET_ENABLED`で切り替える（未設定は無効。従来の「空なら無効」と同じ）。これを呼ぶSAにはRoleBindingを付与しない（4節と同じく、claimと名前の一致のみで判定する）
- **pullを、そのクラスタに配置されたProjectのイメージだけに絞る**: 要求されたscopeのリポジトリ`<project_id>/<repo>`のProjectについて、`cluster_id`が資格情報のクラスタと一致するときだけ`pull`を返す。一致しない、またはProjectが見つからないscopeは空のactionで返す（fail-closed）。`push`は従来どおり返さない
- **Project→クラスタの引き**: Project Serviceから引く。`cluster_id`は作成後に変わらない（ADR-0097）ので、一度引いた結果は**無効化なしでプロセス内にキャッシュする**。引けず、かつキャッシュにも無いときは拒否する（fail-closed）。新規PodのイメージpullがProject Serviceの障害で`ImagePullBackOff`になりうるが、pull済みのイメージで動く既存のPodは影響を受けない
- **ローテーションと配布**: クラスタごとに独立して行える（`minerva-operator service-accounts rotate-secret`をそのクラスタのSAに対して実行し、そのクラスタのノードだけに配る）。ノードのcontainerd設定への配布は、4節と同じくインフラ構築側の責務とし、RUNBOOKにクラスタごとの手順を書く
- **将来の選択肢**: kubeletのcredential provider（Workload Identityで短命トークンを取る方式）に置き換えれば、静的な資格情報自体をなくせる。ノードへのプラグイン導入とkubeletのバージョン依存があるため今は採らない。また、クラスタごとのpull-throughキャッシュは、帯域が問題になった時点で足す（ADR-0097）

## Alternatives Considered

### Alternative 1: ADR-0062のままレジストリを内部専用に保つ
- **Pros**: 実装が最小。認証・公開の設計が不要
- **Cons**: ユーザーが直接イメージを扱えない。Applicationを介さない用途を満たせない
- **Why not**: 汎用のコンテナレジストリとして使いたいというユーザー要件（2026-09-29）を満たさない

### Alternative 2: `Repository` CRDを作り、ADR-0072のBucketと同型にする
- **Pros**: 作成前のメタデータ（公開設定・クォータ等）を持てる。K8sのNamespace境界でProject単位の一覧・クォータを表現できる
- **Cons**: OCIのリポジトリは初回pushで作られるため、CRDとzotの実体が二重管理になりやすい。CRDを作らないpushとの整合をreconcileで取る必要がある
- **Why not**: 公開設定・クォータの要件が出ていない（YAGNI）。要件が出た時点でCRD化を再検討する

### Alternative 3: HarborなどProject単位のRBACを持つレジストリに乗り換える
- **Pros**: Project単位のRBAC・UI・脆弱性スキャンが標準搭載
- **Cons**: ADR-0062で棄却した理由（多コンポーネント構成、minervaのIAM/RBACと重複）が変わらない
- **Why not**: 認可はIAMに一本化する方針と、省リソース方針に反する

### Alternative 4: 内部pullは匿名、外部pullだけ認証（2インスタンス）
- **Pros**: kubeletの資格情報配布が不要
- **Cons**: 同じblobバックエンドを2つのzotが共有するとGCと書き込みの整合性が保証されない。読み取り専用インスタンスでも、書き込み側のGCとの競合を避ける設計が別途必要になる
- **Why not**: 整合性のリスクが、ノード設定への資格情報配布のコストより大きい

## Consequences

### Positive
- Application実行基盤を使わないProjectでも、レジストリだけを単独で利用できる
- 認可がIAMに一本化され、レジストリ用の独自RBACを持たない
- ビルドのpush資格情報が、静的なものではなく標準の短命トークンに統一される（ADR-0062 Decision 3の留保を解消）
- `EnvironmentReconciler`からレジストリ依存が消える
- 新しいCRD・コントローラ・Postgresが増えない

### Negative
- `registry-admin`という新しいプロセスが増える（トークン発行とzot管理の窓口）
- kubelet用のpull資格情報をノード側に配布する運用作業が発生する
- 削除を`registry-admin`経由に限るため、標準のレジストリ管理ツールの削除操作（`skopeo delete`等のdockerトークン経由のdelete）は使えない
- `EnvironmentReconciler`は`ApplicationReconciler`と同じOrchestratorプロセスに残る。Namespace払い出しはApplication以外のワークロード（[ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)のFunction）からも使われる汎用基盤だが、現時点では切り出さない。パッケージ境界だけ分けておき、FaaS着手時に`environment-controller`として切り出す

### Risks
- **zotの設定互換性（実装前に公式ドキュメントとPoCで検証する）**:
  - bearer認証とhtpasswdの併用、bearerトークンの`access`クレームからの`accessControl`へのマッピング
  - S3バックエンドでのblob重複排除がローカルのキャッシュDB（BoltDB等）を要するか。ADR-0062の「専用のPVCを持たない」前提と両立するか
- トークン署名鍵を`registry-admin`が保持する。漏洩すると任意のリポジトリのトークンを偽造できるため、K8s Secretとして管理し、証明書の更新手順（zot側の`cert`の差し替えとの順序）をRUNBOOKに記載する
- 内部システムバケットを全Projectが共有するため、Project単位のストレージクォータをStorage Service側で強制できない。v1ではクォータを設けず、`registry-admin`が使用量を集計するだけにする（上限・課金は別途）
- 外部公開により、大きなblobのアップロードがTraefikのタイムアウト・リクエストサイズ制限に当たる可能性がある。実機で確認する
- リポジトリ名の`<project_id>/`プレフィックスが認可の境界であり、名前の解釈にバグがあると他Projectのリポジトリに到達できる。scopeの解析とプロジェクトIDの一致確認をTDDの対象にする（`../`や`%2F`を含む名前の拒否を含む）
- 削除済みイメージを参照するReleaseは、ロールバックが失敗する（7節）。Release側でダイジェストの実在確認を行う設計は本ADRのスコープ外

## Phase 0検証結果（2026-10-01、zot latest + SeaweedFS S3、実機）

Risksの3点を実際のzotで確認した。**Decision 3・4の前提を2点修正する**。

| 検証項目 | 結果 |
|---|---|
| bearerトークンの`access`クレーム → 認可 | 期待通り。`pull`のみ=push不可、他projectのリポジトリ=401、`actions`が空=401、別の鍵で署名したトークン=401。`kid`ヘッダ無しで検証できる（`kid`付与は不要） |
| 削除 | `delete`actionを含むbearerトークンでDELETEが通る（202）。pull,pushのトークンでは通らない。**zotのadmin資格情報は不要**で、`registry-admin`が`CheckPermission(registry.repositories.delete)`の後に自分で`delete`付きの短命トークンを発行して呼べる |
| `/v2/_catalog` | スコープ`repository::pull`（名前が空）を要求する。結果はクレームで絞られず全リポジトリを返すため、`<project_id>/`プレフィックス絞り込みは`registry-admin`の責務（設計通り） |
| **htpasswdとbearerの併用** | **不可**。bearer有効時、zotは`Authorization`ヘッダを全てbearerとして解析し、Basicは401（`token contains an invalid number of segments`）。→ kubelet用のhtpasswdユーザー案は成立しない |
| **S3バックエンドの`dedupe`** | **`dedupe: true`にはリモートのキャッシュDB（DynamoDB/Redis）が必須**（起動時に`invalid database config`）。v1は`dedupe: false`で運用する（blobはS3上でダイジェスト単位に保存されるため、同一リポジトリ内の重複は発生しない。リポジトリ間の重複排除は得られない） |
| ローカル状態 | `meta.db`・`cache.db`（BoltDB）が`rootDirectory`に作られるが、コンテナを空のローカル状態で作り直してもS3から再構築され、リポジトリ・タグが復元された。**専用PVCは不要**（`emptyDir`で足りる。起動時に再パースの時間がかかる） |

### 修正する決定
- **kubelet用のpull資格情報**: htpasswdは使えない。containerdはレジストリの401後にrealmへBasic資格情報を送るトークンフローを話せるため、トークンエンドポイントがkubelet用の専用ServiceAccount（client credentials）を受け付け、全リポジトリの`pull`のみを許可する短命トークンを返す方式に改める。この「プロジェクト横断のpull」は`CheckPermission`のproject単位判定に乗らないため、trusted system service（ADR-0025）として登録したSAに限る専用経路にする（未実装、Phase 2で設計する）
- **zotのadmin資格情報**: 不要になる。リポジトリ管理gRPCは`registry-admin`が署名する`delete`/`pull`付きトークンでzotを呼ぶ
- **`dedupe`**: v1は無効。リポジトリ間の重複排除が必要になったらRedisを導入して再検討する

## Related

- [container-registry-design.md](../design/container-registry-design.md)・[container-registry-implementation-todo.md](../todo/container-registry-implementation-todo.md): 本ADRを受けて2026-09-29にContainer Registryの設計・実装TODOをApplication実行基盤から分離した
- [ADR-0062](0062-self-hosted-container-registry-zot-on-storage-service.md): Decision 2・3を置き換える。Decision 1（zot + Storage Service）は有効のまま
- [ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md): pushコンテナに渡す資格情報が、標準のトークンエンドポイントで発行する、リポジトリ1つ・`pull,push`のみの短命トークンになる（実zotでpush中のHEADがpull扱いと判明したため、pushのみから修正。2026-10-03）
- [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md): Application実行基盤からの独立と、`OnProjectDeleted`フックの踏襲元
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)/[ADR-0067](0067-workload-identity-token-exchange-via-hydra-jwt-bearer-grant.md): Workload Identityで交換したトークンをトークンエンドポイントが受け付ける
- [ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md): `build-controller`への事前定義ロールの自己申告付与パターン
- [ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md): writeに削除を含めない権限分離の踏襲元
