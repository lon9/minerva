# ADR-0098: サービスの自己申告RoleBindingは「サービスグループ」宛にし、付与できるロールはサービスが宣言する

**Date**: 2026-10-06
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0030](./0030-project-service-enablement.md)・[ADR-0055](./0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md)・[ADR-0069](./0069-build-push-credentials-isolated-in-separate-container.md)（付与先を呼び出し元のSAからサービスのグループへ、付与RPCを汎用の1つへ）、[ADR-0075](./0075-service-lifecycle-declaration-in-service-operator-contract.md)（`DescribeCatalog`に付与可能ロールの宣言を加える）
**Related**: [ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)

## Context

`EnableService`は、Project Serviceが対象サービスの`OnProjectServiceEnabled`を呼び、呼ばれたサービスが自分のRoleBindingをIAMへ自己申告で付与する（ADR-0030）。付与RPCは`GrantEnvironmentReaderRole`・`GrantNotificationFanoutRole`・`GrantBuildPublisherRole`・`GrantBuildTagCleanerRole`とサービスごとにあり、次の2点が固定されている。

- **付与先は呼び出し元のTrusted SA 1つ**。リクエストでは指定できない（権限横取りの防止）。
- **ロール名はIAMのコードに直書き**。サービスを足すたびにIAMのRPCとデプロイが要り、IAMがサービス固有の知識を持つ。

ADR-0097でワークロードクラスタごとに別のTrusted SAとHydra clientを持つ（`orchestrator-<cluster-id>`など）と、次が起きる。

- `service_name`は`trusted_system_services`で`UNIQUE`、`operator_endpoint`もサービスに1つなので、EnableServiceが権限を付与するのはcontrol-plane側のSA 1つだけになる。クラスタ別SAはRoleBindingで認可される面（レジストリのpush/tag削除、環境の読み取り、通知fan-out）で403になる。
- クラスタ別SAは信頼済みclaimだけで通るingest系（`NotificationIngestService`、`StoragePlatformAdminService`）には影響しない。

## Decision

### 1. 付与先は「サービスグループ」にする

サービスごとに1つのグループ（例: `build-controllers`、`orchestrator-controllers`）を**内部プロジェクト**（`services/project.InternalProjectID`、Project Serviceのマイグレーションがシード済み）に作る。テナントProjectのRoleBindingのprincipalをこのグループにする。

- 全サービスで1つのグループにはしない（最小権限。orchestratorのSAにレジストリのpush権限が付くのを避ける）
- クラスタ追加は、そのクラスタのTrusted SAを当該サービスのグループへ入れるだけで済む。テナントProject側のRoleBindingは触らず、有効化済みProjectへのバックフィルも要らない
- 認証はこれまで通りクラスタ別のSA・Hydra client・secret、認可はグループ。グループにシークレットはない
- SAを所属サービスのグループへ寄せるため、SA登録時にオペレーターが「所属サービス」を渡す（`service_name`は1SAに1つで`UNIQUE`のため、別属性とする）。IAMはこれでグループのメンバーを作るだけで、サービスの役割は知らない

### 2. 付与RPCは汎用の1つにする

個別の`Grant*Role`を廃止し、`GrantRoleToServiceGroup(project_id, role_name)`を1つ置く（`requireTrustedSystemService`ガード）。

- 付与先は、認証で特定した呼び出し元SAの所属サービスのグループ。**リクエストでは指定できない**（ADR-0030の自己申告の原則を保つ）
- 付与の実行は従来通り各サービスが行う（`OnProjectServiceEnabled`の中）。付与のタイミングや条件はサービスが決める
- `AlreadyExists`は成功扱い、ロール未登録は`FailedPrecondition`（現行と同じ。EnableServiceは補償削除で戻る）
- グループが未作成なら冪等に作る（ブートストラップの順序が前後しても収束させる）

### 3. 付与できるロールはサービスが宣言し、IAMが検査する

`ServiceLifecycleSpec`（ADR-0075）に`grantable_roles`（事前定義ロール名の列）を加える。`DescribeCatalog`のpullで取り込む経路は、権限・事前定義ロールの登録と同じで、サービス側からIAMへpushする経路はない。

- IAMは宣言を保存するだけで意味を知らない。IAMのコードからサービス固有のロール名が消える
- 付与RPCは、`role_name`が呼び出し元サービスの`grantable_roles`に含まれ、かつ事前定義ロールであることを検査する。基本ロール（owner等）は宣言しても付与できない
- 宣言の信頼の根拠は、オペレーターが登録したエンドポイントからpullした、という点にある（権限登録と同じ）
- 宣言は上書き（置換）。削除したロールは宣言から消える

### 4. ロールの追加

- **既存の事前定義ロールへ権限キーを足す**: カタログを再登録するだけで、`RegisterPredefinedRole`の上書きと全キャッシュ無効化により、有効化済みの全Projectの既存RoleBindingへ反映される（追加の付与は不要。最も安い）
- **新しいロールを付与する（原則としてやらない）**: サービスのコードで`grantable_roles`と付与を足して再デプロイし、**カタログを再登録**する（再登録するまでIAMの宣言は古いままで、検査で弾かれる）。有効化済みProjectへは自動で届かず、多数のProjectへ後から付与し直すのは現実的でないため、**サービス側の再同期は実装しない**。運用ルールとして、サービスごとに名前の変わらない専用ロール（`<service>.controller`等）を1つ持ち、権限の追加は上の「既存の事前定義ロールへ権限キーを足す」方法で行う。複数サービスで共有するロール（`project.environment.reader`等）へ権限を足すと全サービスに効くため、サービス固有の権限を足したくなった時点でサービス専用ロールへ分ける。どうしても新ロール名が要る場合は、その時にバックフィルを個別に検討する

### 5. ブートストラップの順序は固定しない

依存関係は次の通りだが、グループ作成・メンバー追加・付与はすべて冪等にし、順序が前後しても収束させる。ロール未登録の間はEnableServiceが明示的に失敗して補償され、登録後に再試行すれば通る。

1. IAM起動、IAM自身のカタログ登録（`seed-iam-permissions`）
2. 各サービスのTrusted SA登録（所属サービスを指定）
3. 各サービスの`DescribeCatalog`をIAMがpull（権限・事前定義ロール・`grantable_roles`）
4. グループ作成、メンバー登録（内部プロジェクトはProject Serviceのマイグレーションで存在済み）
5. EnableService → 付与

## Alternatives Considered

### Alternative 1: クラスタ別SAごとにRoleBindingを付与する（グループなし）
- **Pros**: IAMのモデルを変えない
- **Cons**: クラスタ追加のたびに有効化済みの全Projectへバックフィルが要る。EnableServiceはSAを知る必要がある
- **Why not**: クラスタ数に比例して付与の数と運用が増える

### Alternative 2: 1つの`workload-controllers`グループに全クラスタ・全サービスのSAを入れる
- **Cons**: orchestratorにbuildのレジストリpush権限などが付く（最小権限に反する）
- **Why not**: サービスごとのグループに分ける

### Alternative 3: ロール名をIAMに直書きしたまま、付与先だけグループにする
- **Cons**: サービスを足すたびにIAMの変更・デプロイが要り、IAMにサービス固有の知識が残る
- **Why not**: 汎用RPC＋宣言にして、IAMをサービス非依存に保つ

### Alternative 4: 宣言による検査を置かず、事前定義ロールであることだけ検査する
- **Pros**: IAMに持たせる情報が増えない。実装が小さい
- **Cons**: 信頼済みサービスが、任意の事前定義ロール（`iam.serviceaccount.admin`相当など）を自分のグループへ付与できる
- **Why not**: 侵害された信頼済みサービスの影響範囲を、宣言した範囲に閉じるため、検査ありとした（2026-10-06決定）

### Alternative 5: NATS JetStreamのイベント（ServiceEnabled）を購読して各クラスタ側で付与する
- **Pros**: 購読側の追加でスケールし、クラスタ追加時のバックフィルも再生で済む（ADR-0090のPROJECT_STATEと同型）
- **Cons**: 付与がeventual consistencyになる。ワークロードクラスタからPlatformのNATSへ届く経路（資格情報・Subject権限・TLS）が要る。ADR-0090は同期の制御をgRPCのまま置き換えないと決めている
- **Why not**: クラスタ数が数個の間は、同期の付与＋グループで足りる。クラスタが大きく増える見込みになったら再検討する

## Consequences

### Positive
- クラスタ追加が「SAをグループへ入れる」だけで済み、有効化済みProjectへの付与の追従が要らない
- IAMのコードからサービス固有のロール名が消え、サービスを足してもIAMの変更が要らない
- 付与はサービスが行う形のまま、付与できる範囲は宣言で閉じる
- 既存ロールへの権限キー追加は、再登録だけで全Projectに反映される

### Negative
- IAMのスキーマ変更が要る（SAの所属サービス、グループのメンバー、`grantable_roles`の保存）
- 宣言の更新が、サービスのデプロイ手順に加わる（カタログの再登録を忘れると付与が弾かれる）
- 新ロール名の付与は有効化済みProjectへ届かない。ロール名を増やさず既存ロールへ権限を足す運用で避ける（再同期は実装しない）

### Risks
- **確認済み（2026-10-08、`e2e/service_group_grant_test.go`）**: (a) 内部プロジェクトに属するグループをテナントProjectのRoleBindingのprincipalにしても、`CheckPermission`は評価する（`ResolveAncestorGroupIDs`は`project_id`で絞らず、RoleBinding作成時にprincipalのProject一致を検査する箇所もない）。(b) グループへのメンバー追加・削除は、そのグループをprincipalとするRoleBindingを持つテナントProjectのキャッシュを無効化する（2026-10-06に`AffectedProjectIDs`を修正、`db/repo/group_repository.go`）。キャッシュ済みの拒否がメンバー追加で許可に変わることまでe2eで確認した。(c) 内部プロジェクトも`EnableCoreServicesForInternalProject`（ADR-0057）から同じ`OnProjectServiceEnabled`→`GrantRoleToServiceGroup`を通るため、追加の対応は要らない
- `grantable_roles`に過大なロールを宣言したサービスは、そのロールを付与できる。宣言はオペレーターが登録したエンドポイントからpullされるため、信頼は権限登録と同じ前提に立つ

## 実装時の変更点

**実装済み（2026-10-08）**。以下は実装した内容。内部プロジェクトのグループ名は`<service>-controllers`、`grantable_roles`は`trusted_system_services`の`service_name`の行に保存し、`GrantRoleToServiceGroup`は呼び出し元SAの`service_group`が指すサービスの行で検査する。残作業はない（新ロールの再同期は実装しない方針に決定済み、§4）。

- IAM: SAの所属サービス属性、サービスグループの冪等作成・メンバー管理、`ServiceLifecycleSpec.grantable_roles`の保存、`GrantRoleToServiceGroup`の追加と`Grant*Role`（`GrantStorageBucketReaderRole`を含む）の削除、汎用の`CreateTrustedRoleBinding`（本番の呼び出し元なし。宣言の検査を迂回できてしまうため）の削除、`pkg/svcoperator`と各サービスの`OnProjectServiceEnabled`の呼び出し先の置き換え
- proto: `serviceoperator/v1`の`ServiceLifecycleSpec`、`iam/v1`の汎用付与RPC（`buf generate`）
- `RegisterTrustedSystemService`の引数（所属サービス）とRUNBOOKの手順（クラスタ別SAの登録、カタログ再登録をデプロイ手順に含める）
- docs: `docs/todo/application-execution-implementation-todo.md`の「クラスタ別Hydra clientはコード変更不要」をingest系に限る形へ修正、`docs/guides/RUNBOOK.md`の「Workload clusters reaching the Platform」を更新
