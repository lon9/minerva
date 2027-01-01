# Manifest

最終確認: 2026-12-23（`feat/manifest-service` ブランチの `b4e2e609b` 時点のコード）

Manifest Service（`manifest-admin`）は、Web Console と MCP から宣言的マニフェストを適用し、テンプレートを保存します。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。設計は [manifest-service-design.md](../../design/manifest-service-design.md)、決定は [ADR-0179](../../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md) と [ADR-0180](../../adr/0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md) です。

## 先に押さえる構造

- 保存するのは **テンプレートだけ** です（専用の Postgres）。適用の結果や望ましい状態は持ちません。
- リソースの読み書きは、**呼び出し元のアクセストークンをそのまま** 公開ゲートウェイ（`MANIFEST_ADMIN_GATEWAY_URL`）へ送ります。宛先の各サービスが、本人のリクエストとして共通 A と共通 B を実行し、監査します。`manifest-admin` 自身の権限でリソースを作ることはありません。
- 解析・差分・適用のエンジンは `sdk/go/manifest` で、CLI と同じものです。
- 自分のサービスアカウントで呼ぶのは、テンプレートの公開範囲を調べる `project-admin`（Traefik internal 経由）と `organization-admin`（直接 gRPC）、監査を送る audit-writer です。
- ワークロードの CRD を直接扱わないので、ワークロードクラスタの振り分け（共通 E）はありません。

## RPC 一覧

### `ManifestService`（テナント向け、:8134）

| RPC | 認可（permission_key） | 他サービス呼び出し | 図 |
|---|---|---|---|
| PlanManifest | `manifest.manifests.apply`（テンプレート指定なら `manifest.templates.read` も） | gateway（組織内テンプレートなら project-admin も） | [あり](#planmanifest) |
| ApplyManifest（ストリーム） | 同上 | 同上 | [あり](#applymanifest) |
| CreateTemplate / AddTemplateVersion | `manifest.templates.create` | なし | 表のみ（本文を検査して保存し、監査） |
| ListTemplates / GetTemplate | `manifest.templates.read` | project-admin（組織内テンプレートを読むとき） | [あり](#テンプレートの参照範囲) |
| DeleteTemplate | `manifest.templates.delete` | なし | 表のみ（作ったリソースは残る） |
| PublishTemplate | `manifest.templates.read` ＋ Organization の owner | project-admin、organization-admin | [あり](#publishtemplate) |
| UnpublishTemplate | Organization の owner、または `manifest.templates.delete` | organization-admin | [あり](#unpublishtemplate) |

### 内部（:8135、Traefik の公開側に出さない）

| サービス / RPC | 認可 | 内容 |
|---|---|---|
| ManifestPlatformAdminService（Create / AddVersion / List / Get / Delete の共通テンプレート 5 RPC） | **Operator のみ**（信頼済みサービスは全て拒否） | 全 Project が読める共通テンプレートの管理。変更は内部用 Project の監査に `actor_type=operator` で残す |
| ServiceOperatorService.DescribeCatalog | Operator または信頼済みサービス | 権限キー、`ALWAYS_ON`、依存は `iam` のみ |
| ServiceOperatorService.OnProjectServiceEnabled | 信頼済みサービス | 準備するものはない |
| ServiceOperatorService.OnProjectDeleted | 信頼済みサービス | [Project のテンプレートを消す](#project-削除時の後始末) |

この listener は `ReverifyInterceptor` で ForwardAuth のヘッダーを再検証します（共通 C）。

## PlanManifest

何も書きません。適用したら何が起きるかと、それを指す `plan_hash` を返します。

```mermaid
sequenceDiagram
    autonumber
    participant C as Console / MCP クライアント
    participant MA as manifest-admin
    participant PG as Postgres (テンプレート)
    participant GW as 公開ゲートウェイ<br/>(Traefik → 各サービス)

    C->>MA: PlanManifest(project_id, manifest か template, environment?)<br/>(共通 A)
    MA->>MA: 共通 B (manifest.manifests.apply)
    MA->>MA: 同時実行の枠を確保 (全体 8、利用者ごと 2)<br/>超えたら ResourceExhausted。全体を 1 分で打ち切る
    opt テンプレート指定
        MA->>MA: 共通 B (manifest.templates.read)
        MA->>PG: 版を読む (参照範囲は後述)
        MA->>MA: パラメーターを展開
    end
    MA->>MA: 解析 (256 KiB、100 リソースまで)
    MA->>GW: ListProjects (本人のトークン)
    MA->>MA: metadata.project がリクエストの Project かを検査<br/>environment の指定を全リソースに適用し、順序を決める
    MA->>GW: 参照を解決する (本人のトークン)
    MA->>GW: ListAvailableServices / ListEnabledServices
    MA->>GW: 現在の状態を読んで差分を計算する
    MA->>MA: PlanHash を作る
    MA->>GW: 参照する Secret に版があるかを確認
    MA-->>C: plan_hash、entries (警告を含む)、disabled_services、<br/>missing_secrets、expanded_manifest
```

押さえておく点:

- **認可は本人のまま**。`manifest.manifests.apply`（Writer 以上）は入口の権限で、作れるリソースは本人の権限で決まります。
- **有効化していないサービス** のリソースは「存在しない」として差分を作り、`disabled_services` で知らせます。
- **ワークロードが引き継ぐアクセス権** を警告に出し、`PlanHash` に含めます（ADR-0180）。Application の `release` や Job の中身が変わる場合に、紐づく ServiceAccount の Role と実効権限（`ListServiceAccountPermissions`、[iam.md](./iam.md)）を読みます。
- 同時実行の枠は、待たせずに拒否します。

## ApplyManifest

差分を作り直し、ハッシュが `plan_hash` と一致するときだけ適用します。1 リソースごとに結果をストリームで返します。

```mermaid
sequenceDiagram
    autonumber
    participant C as Console / MCP クライアント
    participant MA as manifest-admin
    participant GW as 公開ゲートウェイ<br/>(Traefik → 各サービス)

    C->>MA: ApplyManifest(project_id, 本文か template, plan_hash)<br/>(共通 A)
    MA->>MA: 共通 B (manifest.manifests.apply)、plan_hash の必須確認、枠の確保
    MA->>GW: PlanManifest と同じ準備 (本人のトークン)
    alt 有効化していないサービスがある
        MA-->>C: FailedPrecondition
    end
    MA-->>C: heartbeat (ストリーム開始)
    MA->>GW: 差分を作り直す
    alt PlanHash が一致しない
        MA-->>C: Aborted (何も書いていない)
    else 作り直し (replace) が必要
        MA-->>C: FailedPrecondition (何も書いていない)
    end
    MA-->>C: started(total)
    loop 依存順に 1 リソースずつ
        alt トークンの残りが 3 分未満
            Note over MA: 次のリソースを始めない
        end
        MA->>GW: 作成・更新 (本人のトークン。宛先サービスが認可と監査)
        MA-->>C: result(kind, name, status)
        Note over MA,C: 適用中は 10 秒ごとに heartbeat も送る
    end
    MA-->>C: finished(converged, message)
```

押さえておく点:

- **失敗の返し方が 2 段階**。最初の書き込みの前の失敗は RPC のエラー、後は `finished.converged=false` です。
- **切断したら止まる**。クライアントへの送信に失敗するか呼び出しがキャンセルされると、適用を止めます。適用全体は 10 分で打ち切ります。
- **置換と `prune` はしない**。作ったリソースの管理元の印は `console`（テンプレートなら `template-<id>`）で、CLI の `apply --prune` の対象になりません。

## テンプレートの参照範囲

一覧、取得、`plan`、`apply` は、自 Project のテンプレート、同じ Organization の別 Project が公開した版、共通テンプレートを読みます。

```mermaid
sequenceDiagram
    autonumber
    participant MA as manifest-admin
    participant PG as Postgres
    participant PA as project-admin<br/>(ProjectPlatformAdminService)

    MA->>PG: 自 Project と共通テンプレートから探す
    alt 見つからない (一覧は常に所属を引く)
        MA->>PA: GetProjectOrganizations(project_id)<br/>自身の SA・Traefik internal 経由 (結果は 5 分キャッシュ)
        alt 確認に失敗
            Note over MA: Unavailable で拒否 (推測しない)
        end
        MA->>PG: Organization に公開された版を含めて探す
    end
```

- 別の Project から見た公開テンプレートは、最新の版が公開の版になり、作成者は返さず、更新時刻は作成時刻に置き換えます（未公開の版を足した時刻を知らせないため）。
- Organization の接続先が未設定の構成では、公開テンプレートは見えません。

## PublishTemplate

Organization のメンバーは自分の Project を作れるので、Project の権限だけでは全員に見せるテンプレートを置けてしまいます。そのため Organization の owner も要ります。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant MA as manifest-admin
    participant PA as project-admin
    participant OA as organization-admin<br/>(OrganizationPlatformAdminService)
    participant PG as Postgres
    participant AW as audit-writer

    C->>MA: PublishTemplate(project_id, template_id, version)
    MA->>MA: 共通 B (manifest.templates.read)、ID と版の検証
    MA->>PA: GetProjectOrganizations (キャッシュ可)
    MA->>OA: CheckMembership(organization_id, 呼び出し元)<br/>自身の SA・直接 gRPC (毎回)
    alt owner でない
        MA-)AW: 監査 manifest.templates.publish (denied)
        MA-->>C: PermissionDenied
    end
    MA->>PA: GetProjectState (削除依頼中・後始末中でないか、毎回)
    alt 削除依頼中など / 確認に失敗
        MA-->>C: FailedPrecondition / Unavailable
    end
    MA->>PG: 公開の記録 (版は番号で固定)
    MA-)AW: 監査 manifest.templates.publish
    MA-->>C: Template
```

## UnpublishTemplate

- 公開先 Organization の owner は、持ち主の Project の権限なしで取り消せます（`CheckMembership`）。owner でないか、確認できなければ、`manifest.templates.delete` を検査します。
- 公開の記録を消し、監査します。取り消すと、別の Project からはそのテンプレートが見えなくなります（`plan`／`apply` は `NotFound`）。

## Project 削除時の後始末

[Project 削除の後始末](./project.md#project-削除の後始末) が `OnProjectDeleted` を呼び、`manifest-admin` は Project の全テンプレートと公開の記録を消します。失敗は `STATUS_FAILED` で返し、project-admin が再試行します。`ALWAYS_ON` のサービスなので、どの Project の削除でも呼ばれます。

## 根拠

| 内容 | 場所 |
|---|---|
| plan / apply のハンドラ、枠、ストリーム | `services/manifest/server.go`、`services/manifest/apply.go` |
| 上限と時間 | `services/manifest/limits.go` |
| トークンの期限の読み取り | `services/manifest/token.go` |
| 本人のトークンでのゲートウェイ接続 | `cmd/manifest-admin/backends.go` |
| テンプレートの保存 | `services/manifest/templates.go` |
| 参照範囲、公開、取り消し | `services/manifest/publish.go`（`findTemplate`、`PublishTemplate`、`UnpublishTemplate`） |
| Organization と Project の確認 | `services/manifest/organizations.go`、`cmd/manifest-admin/organizations.go` |
| 共通テンプレート | `services/manifest/platform_admin_server.go`、`services/manifest/platform_binding.go` |
| 有効化と削除時の後始末 | `services/manifest/service_operator_server.go` |
| 差分と適用のエンジン | `sdk/go/manifest`（`BuildPlan`、`Apply`、`PlanHash`） |
| 配線 | `cmd/manifest-admin/main.go` |
