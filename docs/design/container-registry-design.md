# Container Registry 設計（`registry-admin` + zot）

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 8章のContainer Registryの詳細設計をまとめる。自前ホストのzotをblobバックエンドにStorage Serviceを使って運用し、`registry-admin`がIAM連携のトークン認証とリポジトリ管理を担う。**Application/Build/Release/Environmentから独立した汎用のProjectスコープのレジストリで、ユーザーが`docker push`/`pull`で直接使える**（[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)）。

実装済み（進捗は[container-registry-implementation-todo.md](../todo/container-registry-implementation-todo.md)を正とする）。2026-09-28に[ADR-0062](../adr/0062-self-hosted-container-registry-zot-on-storage-service.md)で設計し、2026-09-29にApplication実行基盤から独立させ、全経路をIAM連携のトークン認証にする方針に改めた（ADR-0073、ADR-0062 Decision 2・3を置き換え）。同日、本設計をApplication実行基盤の設計書から独立した文書に分離した。実装可能な単位への分解は[container-registry-implementation-todo.md](../todo/container-registry-implementation-todo.md)を参照。

## 1. スコープ方針

| 対象 | 扱い |
|---|---|
| zotの配置・設定（`deploy/helm/zot/`） | 本設計の対象。blobバックエンドはStorage Serviceの内部システムバケット（テナントの`Bucket`とは別。[storage-service-design.md](./storage-service-design.md)） |
| トークン認証エンドポイント（Docker Registry v2） | 本設計の対象。`CheckPermission`に委譲する短命トークンの署名 |
| リポジトリ・タグの一覧/削除gRPC | 本設計の対象。`registry-admin`が署名した短命トークンでzotを呼んで実行 |
| Project削除時の後始末 | 本設計の対象。`OnProjectDeleted`フックで全リポジトリを削除 |
| Application/Build/Release/Environment | **依存しない**。Buildがレジストリへpushする利用者側（[application-execution-design.md](./application-execution-design.md)）。Build側の連携はそちらの文書で扱う |
| ストレージクォータの強制・課金 | **スコープ外**（v1）。使用量の集計のみ |
| Web Console | **対象（2026-10-01に方針変更。当初はYAGNIでスコープ外）**。リポジトリとタグの一覧、リポジトリ・タグの削除（確認ダイアログ付き）のみ。Bucket画面（[storage-service-design.md](./storage-service-design.md)）と並びを揃える。リポジトリの作成画面（作成は`docker push`の暗黙作成）・使用量表示は作らない。バックエンドは既存のRegistryServiceのみで、新規RPCは不要。**タグのダイジェスト表示はv1では行わない**（`ListTags`がタグ名しか返さないため。必要になった時点で`ListTags`にダイジェストを足す） |
| zot自身のUI | **スコープ外**（YAGNI） |
| 脆弱性スキャン | zot組み込みのCVEスキャンを情報提供のみで有効化（ゲートなし、[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)）。署名は見送り。Project単位の使用量ゲージを公開する |
| `Repository` CRD | 作らない。中身の正はzot自身（ADR-0073 Alternative 2。公開設定・クォータの要件が出た時点で再検討） |

## 2. サービス構成

| プロセス | 責務 |
|---|---|
| `registry-admin`（`services/registry`、`cmd/registry-admin`） | Docker Registry v2のトークン認証エンドポイント（`CheckPermission`の後にリポジトリ・action単位の短命トークンを署名して返す）と、リポジトリ・タグの一覧/削除gRPC（`registry-admin`自身が署名した短命トークンでzotを呼ぶ。zotのadmin資格情報は持たない）。CRD・コントローラ・独自Postgresは持たない（中身の正はzot自身）。トークン発行は頻度が低くホットパスではないため、gRPCと同一プロセスとする（YAGNI） |
| zot（`deploy/helm/zot/`） | OCIレジストリ本体。bearer認証（`realm`/`service`/`cert`）でトークンを検証し、blobをStorage ServiceのS3互換APIに書く。全リクエストを認証必須とし、匿名アクセスは許可しない |

## 3. 命名とイメージ参照

- リポジトリ名は`<project_id>/<repo>`。`project_id`（UUID、小文字16進とハイフン）はOCIのリポジトリ名の文字種に収まり、先頭コンポーネントを認可の境界にする
- イメージ参照は`<registry-host>/<project_id>/<repo>@sha256:<digest>`（`Build.status.imageRef`、ダイジェスト固定）

## 4. 認証・認可

zotの`http.auth.bearer`にトークンエンドポイントと署名検証用の証明書を設定する。

1. クライアントは`docker login`または`Authorization: Basic`でトークンエンドポイントを呼ぶ。資格情報は次のいずれか
   - ServiceAccount: `client_id`/`client_secret`（HydraのClient Credentials grantで検証する。CI/CD用）
   - Minerva access token: ユーザー名は固定値、パスワードにaccess token（Workload Identityで交換したトークン、Device flowで得たトークン）
2. リクエストされたscope（`repository:<project_id>/<repo>:pull,push`）ごとに`pkg/authz`の`CheckPermission`を呼び、許可されたactionだけを含む短命なトークン（既定5分）を署名して返す。権限がない、またはprojectが不一致のscopeは空のactionで返す（fail-closed）
3. トークン発行は`pkg/auditlog`で記録する（project、repository、要求action、許可action、principal）。docker push/pull自体の個別監査はv1では持たない

### 利用手順（`docker login`/`docker push`）

リポジトリ名は`<registry-host>/<project_id>/<repo>`。`<project_id>`と`<repo>`は小文字のOCI名のみで、`../`や大文字は拒否される。リポジトリは初回の`docker push`で暗黙に作られる（先に作る手順はない）。

```sh
# ServiceAccount（CI/CD）: client_id / client_secret をそのまま使う
echo "$CLIENT_SECRET" | docker login <registry-host> --username "$CLIENT_ID" --password-stdin

# ユーザー（Device flowで得たaccess token）: ユーザー名は固定値 minerva-token
echo "$ACCESS_TOKEN" | docker login <registry-host> --username minerva-token --password-stdin

docker push <registry-host>/<project_id>/api:v1
docker pull <registry-host>/<project_id>/api:v1
```

- pushには`registry.repositories.write`（事前定義ロール`registry.repositories.publisher`）、pullには`registry.repositories.read`が当該Projectで必要。権限がなければ`docker`側には認可エラーとして表面化する（fail-closed）
- トークンの有効期間は既定5分。長いpushでは`docker`が自動で再取得する
- 削除はdockerからはできない（トークンに`delete`を載せない）。`minerva repositories delete`・`minerva repositories tags delete`、またはWeb ConsoleのRegistryページ（`/o/:org/p/:project/registry`）から行う

| 権限キー | 対象操作 |
|---|---|
| `registry.repositories.read` | ListRepositories, ListTags、およびdocker pull（トークンの`pull` action） |
| `registry.repositories.write` | docker push（トークンの`push` action。リポジトリの暗黙作成を含む）。削除は含めない |
| `registry.repositories.delete` | DeleteRepository, DeleteTag（`registry-admin`のgRPCのみ。dockerトークンには`delete`を載せない） |

- **削除はdockerのトークン経由では許可しない**。`DeleteRepository`/`DeleteTag`は`registry.repositories.delete`のCheckPermissionの後に、`registry-admin`が`delete`action付きの短命トークンを自ら署名してzotに送り、削除が常にIAMを通る（2026-10-01の実機検証でzotはこれを受け付ける。zotのadmin資格情報は不要）
- 事前定義ロール`registry.repositories.publisher`（`registry.repositories.read`と`write`。deleteは含まない。実zotではpush中のblob/manifestのHEADがpull扱いのため、writeだけでは`crane push`が401になる、2026-10-03確認）を`PredefinedRoleSpecs`に登録する。Build実行のpush資格情報の権限元になる（連携は[application-execution-design.md](./application-execution-design.md)）
- **kubeletのpull**: ワークロードクラスタごとに読み取り専用のpull資格情報（クラスタごとの専用ServiceAccount、`service_name`は`registry-kubelet-<cluster_id>`）を持ち、そのクラスタに配置されたProjectのイメージだけをpullできる（[ADR-0073](../adr/0073-container-registry-as-independent-project-scoped-service-with-token-auth.md) 8節、2026-10-06）。以下は従来の説明（単一クラスタ構成の場合は1つのクラスタとして同じ）: 読み取り専用のpull資格情報（専用ServiceAccount）を、ノードのcontainerdのレジストリ設定に置く。テナントのNamespaceには置かない。zotはbearer有効時にhtpasswdのBasicを受け付けない（Phase 0検証）ため、containerdがrealmへBasic資格情報を送るトークンフローで、トークンエンドポイントがこのSA（trusted system service）を受け付け、全リポジトリの`pull`のみの短命トークンを返す。このプロジェクト横断の経路は専用に実装済み（TODO Phase 2）。登録・ノードへの配布・ローテーションの手順は[RUNBOOK](../guides/RUNBOOK.md)「Container Registry」。ノードへの配布自体はインフラ構築側の責務
- トークン署名鍵は`registry-admin`が保持しK8s Secretで管理する。証明書の更新手順（zotの`cert`は1枚で`kid`も無いため新旧の重複期間は作れず、短い失効窓が出る）は[RUNBOOK](../guides/RUNBOOK.md)「Container Registry」に記載する

## 5. 外部公開

`registry.<domain>`のTraefik `IngressRoute`（TLS終端、レート制限）を設ける。Dockerクライアントは独自のトークンフロー（401 + `WWW-Authenticate`でrealmを案内）を使うため、[ADR-0002](../adr/0002-traefik-as-edge-gateway.md)のJWT検証ForwardAuthはこのルートには適用しない。認証はzot自身のbearer検証が担う。

## 6. データストア

`registry-admin`は独自Postgres・CRDを持たない。リポジトリの中身の正はzot自身で、トークン署名鍵はK8s Secretとして持つ。

## 7. 横断的関心事との接続

- **監査ログ**: トークン発行と、リポジトリ・タグの削除を`pkg/auditlog`で送信する
- **Observability**: 既存のgRPCインターセプタ（[observability-design.md](./observability-design.md)）を適用する
- **サービス有効化（[ADR-0030](../adr/0030-project-service-enablement.md)）**: ワークロード機能として`OPT_IN`（Projectごとに`EnableService`で有効化する）。Projectごとのハード依存はなく、`depends_on`は空。blobを置くStorageの内部システムバケットはプラットフォーム全体のもので、Projectごとにテナント向けStorageを有効化する必要はない（[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)）
- **Project削除**: Project Serviceの非同期カスケード（[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)）から、猶予期間の満了後に`OnProjectDeleted(project_id)`を受け、当該Projectの全リポジトリを削除する。冪等で、`DONE / IN_PROGRESS / FAILED`を返す。Bucketの論理削除と違い、レジストリ側の追加の猶予は設けない（イメージはソースから再ビルドできるため）。zotのGCでblobを回収する。Buildより後の段で実行される（BuildがRegistryに依存するため）
- **参照整合性**: `registry-admin`はRelease/Applicationを知らないため、参照されているイメージの削除を検知して拒否しない。参照は常にダイジェスト固定で、削除された場合はデプロイ時の`ImagePullBackOff`として表面化する

## 8. リポジトリ構成への追加

```
/proto/paas/registry/        # (新規) ADR-0073
/services/registry/          # registry-admin
/cmd/registry-admin/         # トークン認証エンドポイント + リポジトリ管理gRPC
/deploy/helm/zot/            # ADR-0062。コンテナレジストリ本体
```

## 9. 他サービスとの関係

- **Storage Service（一方向依存）**: zotのblobバックエンドとして内部システムバケットを使う。Storage Service側はレジストリを知らない
- **Application実行基盤（利用者側）**: `build-controller`が、当該Buildのリポジトリ1つ・`push`のみにscopeを絞った短命トークンを取得し、pushコンテナにだけマウントする（[ADR-0069](../adr/0069-build-push-credentials-isolated-in-separate-container.md)）。`Build.spec.applicationRef`は任意で、`destination.repository`でpush先を指定できる。`EnvironmentReconciler`はレジストリを知らない（テナントNamespaceからzotへのegress遮断は廃止）

## 10. 未決定・要検討事項

実装前の検証事項（ADR-0073 Risks）:

- **zotの設定互換性**: 検証済み（2026-10-01）。結果と修正はADR-0073末尾を参照（htpasswdとbearerは併用不可、`dedupe`は無効、zotのadmin資格情報は不要）
- **大きなblobのアップロード**: Traefikのタイムアウト・リクエストサイズ制限に当たらないか実機で確認する
- **スコープ解析**: `<project_id>/`プレフィックスが認可の境界であり、`../`・`%2F`・大文字・プレフィックス偽装を含む名前の拒否をTDDで網羅する

引き続きスコープ外: ストレージクォータの強制（内部システムバケットを全Projectが共有するためStorage Service側で強制できない）、Release側でのダイジェスト実在確認、Build自体のEnvironmentからの独立（ADR-0073のスコープ外）。
