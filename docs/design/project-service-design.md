# Project Service 設計

[control-plane-architecture.md](../architecture/control-plane-architecture.md) で定義した Project Service（Project → Environment のテナント管理。Organizationは[ADR-0021](../adr/0021-organization-as-separate-service.md)により別サービスとする）の詳細設計。[ADR-0004](../adr/0004-flat-user-project-no-organization.md) と [iam-service-design.md](./iam-service-design.md) 1章の既存決定を前提に、これまで未実装だった「Project」を実際のリソースとして実装するための設計をまとめる。

## 1. スコープ方針

ADR-0004を踏襲し、**Organizationは作らない**。

| 階層 | 扱い |
|---|---|
| Organization | **作らない**（ADR-0004）。Phase5で導入する際もProject Serviceには統合せず、独立したOrganization Serviceとして実装する（[ADR-0021](../adr/0021-organization-as-separate-service.md)） |
| Project | 本サービスが所有する唯一の一級リソース。IAMのRBACスコープ（`project_id`）と1:1対応する |
| Environment | Project配下のサブリソースとして扱うが、**権限スコープを持たない**（iam-service-design.md 1章）。Projectの権限がそのままEnvironmentにも及ぶため、Environmentに対する独立したRoleBinding/認可チェックは存在しない |

Environmentは「本番/ステージング等のタグ」に近い位置付けであり、[control-plane-architecture.md](../architecture/control-plane-architecture.md)の「Namespace = Project/Environment」の通り、将来Orchestrator ServiceがK8s Namespaceを払い出す際のキーとして使われることを見込む（実際の命名は`env-{environment_id}`に決定、[ADR-0059](../adr/0059-environment-crd-for-namespace-bootstrap.md)）が、Namespace払い出し自体はOrchestrator Serviceの責務であり、本サービスはEnvironmentのメタデータ（名前・作成日時）を管理するのみでK8sには一切触れない。

### Project作成

iam-service-design.md 1章で既に決定済みの挙動をそのまま踏襲する:

- 認証済みユーザーであれば誰でもProjectを作成できる（Organization membership等の事前条件なし)
- 作成者には作成と同時に、そのProjectに対するOwnerロールのRoleBindingが自動付与される

後者はProject Serviceの外（IAM Admin）が持つ操作であるため、サービス間呼び出しが必要になる（3章）。

## 2. サービス構成（プロセス分離）

IAMはホットパス（高頻度の認可チェック）を抱えるためAdmin/Authzの2プロセスに分離した（iam-service-design.md 2章）が、Project Serviceの操作（Create/Get/List/Delete）はいずれも低頻度のCRUDであり、Project自体が認可判断を下すこともない（認可判断は常にIAM Authzが行う）。よって**単一プロセス**とする（YAGNI、分離が必要になった時点で見直す）。

- `services/project`: ビジネスロジック（IAM Adminの`services/iam/admin`に相当する配置）
- `cmd/project-admin`: エントリポイント（IAMの`cmd/iam-admin`に相当）

## 3. 認可: Project作成とOwner自動付与

Project ServiceはIAMのRBACカタログを直接操作しない。Project作成時のOwner RoleBinding付与は、Project ServiceがIAM AdminのConnectクライアントとして`CreateRoleBinding`を呼び出すことで実現する（サービス間のgRPC/Connect呼び出し）。

- 呼び出し元Principal: リクエストを行った認証済みUser本人ではなく、**Project Service自身**が発行者となる必要がある（Userのアクセストークンをそのまま転送する方式だと、Userがまだ当該Projectに対するRoleBindingを持たない=CheckPermissionが通らない状態でCreateRoleBindingを呼ぶことになり、fail-closedにより拒否される「鶏と卵」問題が生じる）
- よってProject ServiceはIAMにServiceAccountとして登録し、Client Credentials Grant（iam-service-design.md 7章「ServiceAccount（Client Credentials）とHydraの対応」）でアクセストークンを取得してIAM Adminを呼び出す
- このServiceAccountに「新規project_idへのCreateRoleBinding」を許可する権限は、現行のIAM RBACが「Project単位のスコープ」を前提にしている（9章参照）ため、通常のRoleBinding付与では表現できない（付与しようにも、対象project_idにRoleBindingが1件も存在しない）。この点は[ADR-0020](../adr/0020-project-service-owner-bootstrap-bypass.md)で決定済み: IAM Adminの`CreateRoleBinding`が、信頼済みのProject Service ServiceAccount（`hydra_client_id`で識別）かつ対象project_idのRoleBindingが0件の場合に限り`CheckPermission`を経由しないブートストラップ特例を持つ。付与後は通常のRBACに従う（恒久的な特権ではない）

失敗時（IAM Admin呼び出しがエラーになった場合）の扱い:

- Project行の作成とRoleBinding付与を1つのDBトランザクションにはできない（別サービス・別データベースのため）
- Project作成後にRoleBinding付与が失敗した場合、Projectだけが作成されOwnerが誰もいない「孤児Project」が発生しうる。最小実装ではCreateProjectのRPCハンドラ内でRoleBinding付与まで待ち合わせ、失敗時はProject行を削除してエラーを返す（補償トランザクション）。将来的な整合性強化（アウトボックスパターン等）はYAGNIとして見送る

## 4. データモデル

Project Serviceは**自前のPostgresデータベース**を持つ（IAMの`db`パッケージ・`iam`データベースとは別。6章参照）。IAMとの結合点は`project_id`という文字列のみで、外部キー制約等のDBレベルの結合は行わない（アーキテクチャ図の通りサービスごとに独立したデータストアを持つ設計に合わせる）。

```sql
projects (
  id               TEXT PRIMARY KEY,   -- ULID等。IAM側のrole_bindings.project_id等と同じ値空間の文字列
  name             TEXT NOT NULL,
  created_by       TEXT NOT NULL,      -- 作成者のUser ID(IAM側)。外部キーではなく単なる文字列参照
  -- organization_id: 2026-09-25、Phase 5で追加(db/project/migrations 000005)。
  -- Organization Serviceのorganizations.idへの文字列参照(FKなし、ADR-0058
  -- Decision 3)。必須・不変。既存の唯一の行(固定ID内部Project、000003)は
  -- 予約済み固定UUID`00000000-0000-0000-0000-000000000001`にバックフィル済み
  -- (ADR-0058の2026-09-25追記)。
  organization_id  TEXT NOT NULL,
  created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
  updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
)

environments (
  id            TEXT PRIMARY KEY,
  project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  name          TEXT NOT NULL,      -- 'production'/'staging'等。Project内でユニーク
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
  task_id       TEXT REFERENCES tasks(id),  -- 所有するTask。無ければNULL（ADR-0157）
  UNIQUE (project_id, name)
)

-- 作業単位（ADR-0157）。期限かCloseTaskで、所有するEnvironmentをDeleteEnvironmentと同じ経路で削除する。
-- Projectに属する所有リソース（Bucket、Secret、Topic、Subscription、CustomDomain）は、持ち主のサービスがtask_idを保存する
tasks (
  id              TEXT PRIMARY KEY,
  project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  parent_task_id  TEXT REFERENCES tasks(id),
  description     TEXT NOT NULL,
  created_by      TEXT NOT NULL,
  client_id       TEXT NOT NULL,
  expire_time     TIMESTAMPTZ NOT NULL,   -- 既定24時間、作成から最長7日
  state           TEXT NOT NULL,          -- ACTIVE → CLOSING → CLOSED
  ...             -- 片付けの失敗の理由・回数・次の試行時刻
)
```

project-adminは15秒ごとにTaskを掃引する（advisory lockで1レプリカだけ）。期限切れを`CLOSING`にし、次の順で片付けて`CLOSED`にする。(1) `OnTaskClosed`でRouting（経路の削除にNamespaceが要る）、(2) 所有するEnvironmentの削除、(3) Environmentが消えたらPub/Sub、Storage、Secretの`OnTaskClosed`。Projectで一度でも有効化したサービスを呼び（無効化してもデータは残るため、[ADR-0076](../adr/0076-service-enablement-policy-core-always-on-workload-opt-in.md)決定5）、全部が`DONE`になるまで`CLOSED`にしない。各サービスは`task_id`付きの作成の前後で`CheckTaskOpen`を呼ぶ。失敗は1分から最長1時間の間隔で再試行する。

Project削除時、配下のEnvironmentはカスケード削除する（`ON DELETE CASCADE`）。IAM側のRoleBinding/CustomRole等、`project_id`でそのProjectを参照している行の削除は、[ADR-0074](../adr/0074-project-lifecycle-soft-delete-and-async-cascade.md)で解決した。Projectは論理削除（`DELETE_REQUESTED`、猶予期間30日）とし、満了後の非同期カスケード（`DELETING`）の最後の段で、IAMの`DeleteProjectAuthorizationData(project_id)`（信頼済みシステムサービス専用）を呼んで削除する。その他のサービスへの後始末は、`OnProjectDeleted`フックで依存の逆順に行う（[ADR-0075](../adr/0075-service-lifecycle-declaration-in-service-operator-contract.md)）。本ドキュメントの`projects`テーブルへの`state`・`delete_requested_at`列の追加と、`project_deletion_tasks`テーブルの追加は、実装計画に含まれる。

## 5. proto定義（`paas.project.v1`）

`/proto/paas/project/v1/` 配下に配置する。IAMの構成（iam-service-design.md 8章）に倣い、公開APIと内部限定APIをファイルで分ける。RPCの一覧は設計書に複製するとずれるため、実ファイルを参照する。

| ファイル | サービス | 公開範囲 |
|---|---|---|
| [`project.proto`](../../proto/paas/project/v1/project.proto) | `ProjectService`（Project/EnvironmentのCRUD・`UndeleteProject`、サービスの有効化/無効化・一覧） | Traefik経由で公開 |
| [`project_platform.proto`](../../proto/paas/project/v1/project_platform.proto) | `ProjectPlatformAdminService`（状態・所属Organization照会、削除タスク管理、クラスタ管理、クォータ予約/整合など） | 内部限定（`requireTrustedSystemService`/Operator） |

設計方針（iam-service-design.md 8章と共通）:

- ページネーションは`page_size`/`page_token`（google.aip.dev標準パターン）
- ~~`ListProjects`は呼び出し元による権限フィルタなし~~。2026-09-25、[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md) Decision 5に基づき実装した（[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md) Phase 5）: `ListProjects`は呼び出し元principalが所属するOrganizationのProjectのみを返す（`OrganizationPlatformAdminService.ListOrganizationIDsForPrincipal`で取得したorganization_id一覧による絞り込み）。従来の「全件返却、UI側のCheckPermissionに委ねる」というYAGNI方針（web-console-design.md 9章）はこれで解消された。副次的な効果として、[ADR-0025](../adr/0025-trusted-system-service-role-binding-registry.md)の2026-09-22追記が指摘していた「固定ID内部Project（`00000000-0000-0000-0000-000000000000`）が全テナントに露出している」既知のギャップも解消された: 内部Projectの`organization_id`は予約済み固定UUID（プラットフォームOrganization、ADR-0058の2026-09-25追記）で、一般テナントはそのOrganizationのメンバーではないため`ListProjects`結果に現れない
- 2026-10-31: `UpdateProject`・`UpdateEnvironment`を追加した（変更できるのは`name`のみ。`organization_id`・`cluster_id`は不変）。`UpdateProject`は`ACTIVE`のProjectに限り、`UpdateEnvironment`はProject内の名前重複を`ALREADY_EXISTS`で返す。権限は`project.projects.update`・`project.environments.update`（[project-service-implementation-todo.md](../todo/project-service-implementation-todo.md) Phase 9）
- `CreateProjectRequest`は`organization_id`を必須フィールドとして持つ（ADR-0058 Decision 4）。Project ServiceはOrganization Serviceの内部限定RPC`OrganizationPlatformAdminService.CheckMembership`で呼び出し元principalが当該Organizationのメンバーであることを確認してから作成する

## 6. ローカル開発: Postgresインスタンス共有方針

本番/実デプロイでは独立したPostgresインスタンスを持つ想定だが、ローカル開発環境ではリソース節約のため既存の`docker-compose.yml`の`postgres`サービス（IAMの`iam`データベースが動いているコンテナ）に**同居**させる。

- 同一Postgresサーバプロセス上に、IAM用`iam`データベースとは別に`project`データベースを追加する
- 公式`postgres`イメージは`POSTGRES_DB`環境変数では1つのデータベースしか自動作成しないため、`docker-entrypoint-initdb.d`に`CREATE DATABASE project;`相当の初期化スクリプトを追加する（IAMの`iam`ロールとは別に`project`ロール/データベースを分離する）
- `.env.example`に`PROJECT_ADMIN_DATABASE_URL=postgres://project:project@localhost:5432/project?sslmode=disable`を追加する（`IAM_ADMIN_DATABASE_URL`と同じホスト・ポート、別データベース名・別ロール）
- 本番環境ではこのDSNを独立したPostgresインスタンスに向けるだけでよく、コード側に本番/ローカルの分岐は不要

## 7. Web Console統合

`web/console/src/app/shell/index.tsx`に既にある「Project Switcher（プレースホルダ、Phase 5と表記されているが実体はこのProject Serviceの実装待ち）」を実際のProject一覧・切り替えUIに置き換える。加えて新規`web/console/src/features/projects`を追加し、Project一覧・作成画面を実装する（既存`features/iam`と同じ構成: Connectクライアント経由でRPCを1:1で叩くコンポーネント + RTLコンポーネントテスト）。

既存のrole-bindings/roles等の画面が「Project IDをテキスト入力させる」実装になっている問題（本ドキュメントの直接の動機の一つ）は、Project Service実装後にこの新しいProject一覧から選択させるUIへ置き換える別タスクとする。

## 8. 未確定事項

- ~~**サービス間認証**~~: [ADR-0020](../adr/0020-project-service-owner-bootstrap-bypass.md)で解決済み（3章）。Phase3着手のブロッカーは解消された
- ~~**ListProjectsのフィルタリング**~~: [ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)で決定済み。RoleBindingベースのフィルタではなく、Organization membershipによる絞り込みを採用する（5章）。実装は[organization-service-implementation-todo.md](../todo/organization-service-implementation-todo.md) Phase 5（未着手）
- **Project削除時のIAM側後始末**: Phase1では対応しない。`project_id`はサービス間で単なる文字列参照であり外部キー制約を持たないため（4章）、Project削除後もIAM側の`role_bindings`/`roles`（custom）は`project_id`参照行として残り続けるが、その`project_id`に対する新規CheckPermission呼び出しは今後発生しないため機能的には無害（アクセス可能なリソースが実在しない参照が残るだけ）。将来的な後始末（Project削除イベントを購読する非同期ジョブ、または定期的な整合性チェックバッチ）はYAGNIとして見送り、必要になった時点で改めて設計する
- ~~**Organization復活時の移行設計**~~: [ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)で決定済み。実装場所（Project Serviceには統合せず独立したOrganization Service）は[ADR-0021](../adr/0021-organization-as-separate-service.md)、認可モデル・Project必須所属化は[ADR-0058](../adr/0058-organization-service-membership-and-mandatory-project-scope.md)を参照。詳細設計は[organization-service-design.md](./organization-service-design.md)
