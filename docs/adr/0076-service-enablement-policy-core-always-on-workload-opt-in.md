# ADR-0076: 制御プレーンの基盤サービスは常時有効、ユーザーのワークロード機能は`EnableService`による任意加入とする

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)・[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)（Storage/Registryを`EnableService`の対象外＝常時有効とした決定）、[storage-service-design.md](../design/storage-service-design.md) 6章・[container-registry-design.md](../design/container-registry-design.md) 7章・[application-execution-design.md](../design/application-execution-design.md) 4章のサービス有効化の記述

## Context

[ADR-0030](0030-project-service-enablement.md)は、Google Cloudのように、Projectごとにサービスを有効化する`EnableService`を導入した。しかし2026-09-29時点の設計は、Storage・Container Registry・Application/Build/Releaseをすべて「`EnableService`の対象にしない、全Projectで常時有効」としている（ADR-0072/0073、各設計書）。

この方針には次の問題がある。

- **使わないProjectにも資源を持たせる**: 省リソース優先の技術選定基準（2026-09-09）に合わない。Namespace・ServiceAccount・RoleBindingなどが、使わないProjectにも作られる
- **削除カスケードの宛先が導けない**: 常時有効のサービスは、有効化の記録（`project_service_enablements`）に残らない。Project Serviceが、削除時の宛先を別途持つ必要が生じる（ADR-0074・ADR-0075）
- **分類の基準が曖昧**: 通知は常時有効（ユーザー決定 2026-09-24、`CoreServiceEnabler`）、監査ログは登録のみが確認できる状態で、なぜワークロード系まで常時有効なのかの根拠が薄い

## Decision

### 1. サービスを2つに分類する

| 区分 | 基準 | 有効化 |
|---|---|---|
| 基盤（core） | プラットフォームの認可・組織・課金単位・可観測性など、すべてのProjectで常に前提となる機能。ユーザーが無効化する合理的な理由がない | `ALWAYS_ON`。`CreateProject`の`CoreServiceEnabler`が付与し、無効化できない |
| ワークロード機能 | ユーザーのアプリケーションを実行・保管・配布するための機能。使わないProjectがありうる | `OPT_IN`。`EnableService`で有効化する |

分類の判断基準は、「そのProjectがワークロードを持たなくても、このサービスは必要か」とする。必要なら基盤、不要ならワークロード機能。

### 2. 分類案

| サービス | 区分 | 理由 |
|---|---|---|
| IAM、Project、Organization | 基盤 | 認可・Project・組織の前提 |
| Notification | 基盤 | 既存の決定（2026-09-24）を維持 |
| Audit Log | 基盤 | Admin相当の記録は常時必要。**アーカイブ（`archive_enabled`）は別途Projectごとのopt-in**であり、ホット層（ClickHouse）はStorageなしで動く |
| Storage Service | ワークロード | ユーザーのデータ保管 |
| Container Registry | ワークロード | ユーザーのイメージ配布 |
| Application / Build / Release | ワークロード | ユーザーのCaaS。使わないProjectがある |

**ハード依存**（ADR-0075の`depends_on`。2026-09-29に各設計書と照合して確定）:

| サービス | `depends_on` | 根拠 |
|---|---|---|
| Application | なし | |
| Build | Application、Registry | BuildのCRDはApplication側が払い出す`env-<environment_id>`Namespaceに置かれる。成果物はRegistryへpushする |
| Release | Application、Build | Releaseは`buildRef`経由でのみイメージを参照し、Registryを直接は使わない（application-execution-design.md 3.4章） |
| Registry | なし | zotのblobは、Storageの**プラットフォーム内部のシステムバケット**に置く（storage-service-design.md 1章）。Projectごとにテナント向けStorageを有効化する必要はない |
| Storage | なし | |

**ソフト依存**（2026-09-29の追記: [ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md) Decision 5により、`kind=SOFT`の辺として`depends_on`に含める。有効化の自動化・無効化の拒否は行わず、削除順序にのみ効く。利用時の検査は、そのサービス自身が行う。全サービスは、IAMに`HARD`依存する）: `source.type=tarball`のBuild → Storage（テナントのBucket上のオブジェクトを参照する）、監査ログのアーカイブ → Storage（Decision 3）。Application → Storageも、ユーザーが明示的にBucketを使う場合のみで、ハード依存に含めない（ADR-0072 Decision 5）。

**クリーンアップ依存**（2026-10-30の追記）: `kind=CLEANUP`の辺は、削除順序にはSOFTと同じく効き、さらに「このサービスがそのProjectで有効なら、相手サービスの`OnProjectDeleted`も、相手が未有効でも削除カスケードの宛先に含める」。Environment CRDとそのNamespaceを払い出して消すのはApplicationだけだが、Function・Database・Build・Releaseは`pkg/envensure`で自分のEnvironmentを作り、Applicationを有効にしないProjectでも使える。Kindスタックで、Function、Build、Registry、PubSubだけを有効にしたProjectを削除しても、Environment・Namespace・Function・Buildが残ることで見つかった。Function・Database・Build・Release → Applicationを`CLEANUP`で宣言する。有効化の自動化・無効化の拒否はしない（SOFTと同じ）。決定5の「未有効のopt-inサービスは呼ばない」は、`CLEANUP`の辺の相手を除いて維持する。

Project削除のカスケード順（ADR-0074・ADR-0075）は、この依存から、Release → Build → Application・Registry・Storage（同じ段は並列）、最後にIAM、となる。BuildログやRegistryのblobは、プラットフォーム内部バケットのうち当該Projectの分を、Build・Registryそれぞれが`OnProjectDeleted`で削除する。

### 3. 監査ログのアーカイブは、Storageの有効化を促す形にする

監査ログが基盤（常時有効）であっても、Storageを常時有効にはしない。アーカイブの設定（`archive_enabled=true`）時に、そのProjectでStorageが有効かを確認し、未有効なら、設定を拒否して有効化を促すエラーを返す。これは、ハード依存ではなくソフト依存（ADR-0075 Decision 1）として、Audit Log Service自身が検査する。

### 4. 既存の常時有効前提を、有効化時の処理へ移す

現在、`CreateProject`（および内部Projectの`EnableCoreServicesForInternalProject`、ADR-0057）は、Applicationを`CoreServiceEnabler`経由で起動し、`project.environment.reader`のRoleBinding自己付与を行う（application-execution-design.md 4章）。ワークロード機能が任意加入になると、この付与は`OnProjectServiceEnabled`（ADR-0030）の中へ移す。`CreateProject`の必須の付与は、基盤サービス（Notification等）のみに縮む。

内部Project（ADR-0057）は、運用者が必要なワークロード機能を`EnableService`で有効化する。自動では有効化しない。

### 5. 有効化状態を、削除カスケードの宛先の入力にする

`OPT_IN`サービスの宛先は、そのProjectで**一度でも有効にした**サービスに限る（2026-12-23改定。下の追記）。`ALWAYS_ON`サービスは、レジストリ上の全サービスが宛先になる。宛先の確定は、ADR-0074 Decision 2の通り、`DELETING`への遷移時のスナップショットで行う。無効化済み（`DisableService`後）のサービスは、無効化時に自身のデータをどう扱うかを、そのサービスの設計で決める（本ADRの対象外。Storageは、無効化してもBucketは残す想定で、Project削除の宛先には残す）。

### 追記（2026-12-23）: 後始末の宛先は「一度でも有効にした」サービスにする

今有効なサービスだけを宛先にすると、無効化してからProjectを削除した場合に後始末が呼ばれず、データが残る。`DisableService`はデータを消さないためである。

- `project_service_history(project_id, service_name)`を追加する。`EnableService`が有効化の行と同じ文で書き、`DisableService`では消さない。Projectの行は削除後も残るので、履歴も残る
- Project削除の宛先（`CLEANUP`の辺の起点を含む）、Environment削除の通知、タスク終了の通知は、この記録を見る
- 依存の検査、`ListEnabledServices`、IAMの権限マスク（ADR-0100）は、今有効なサービスを見る（変更なし）
- 一度使ったサービスがレジストリから外れると、無効化済みでもProject削除は保留になる。削除の通知先が停止していると、無効化済みでもEnvironment削除は失敗し、再試行が要る

### 追記（2026-12-23）: `manifest`は常時有効にする

`manifest`は、決定1の基準（ワークロードの無いProjectでも必要か）には当たらないが、`ALWAYS_ON`にする。有効化で用意するものが無く、Projectごとに持つのは利用者が作ったテンプレートだけで、適用は利用者本人の権限で認可するためである（[ADR-0179](0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)）。`ListAvailableServices`は、常時有効なサービスの名前も別の項目で返す。Consoleは、これで構成に`manifest`があるかを判定する。

## Alternatives Considered

### Alternative 1: 現状維持（ワークロード機能も常時有効）
- **Pros**: 有効化の手順がなく、ユーザーにとって単純。CLI/Consoleに「サービス有効化」画面が不要
- **Cons**: 使わないProjectにも資源が作られる。削除カスケードの宛先を、別途管理する必要がある
- **Why not**: 省リソース方針と、宛先を導く要件に合わない

### Alternative 2: すべてのサービスを任意加入にする（基盤も含む）
- **Pros**: 分類の基準が不要で、一様
- **Cons**: IAM・Project・Organizationは、無効化できてもProjectが成立しない。通知は既に常時有効と決定済み
- **Why not**: 無効化に意味がないサービスまで、有効化の手順を課すことになる

### Alternative 3: Storageを、監査ログのアーカイブのために常時有効にする
- **Pros**: アーカイブの設定時に、有効化の手順が要らない
- **Cons**: アーカイブを使わないProjectにも、Storageの資源が作られる。ホット層はStorageなしで動く
- **Why not**: アーカイブはProjectごとのopt-in（`archive_enabled`）であり、Storageを常時有効にする理由にならない

## Consequences

### Positive
- 使わない機能の資源が、Projectに作られない（省リソース）
- 有効化の記録が、削除カスケードの宛先のうちワークロード機能の分を導く
- 「基盤かワークロードか」の基準が、サービス追加時の判断に使える
- 依存を持つサービスは、ADR-0075の自動有効化により、有効化の手順が増えない

### Negative
- ユーザーが、使う機能を`EnableService`で有効化する手順が増える。CLI/SDK/Web Consoleに、有効化の導線が要る
- Application/Build/Release/Storage/Registryの設計書と実装計画（TODO）の「常時有効」の記述を、書き換える必要がある
- ワークロード機能の初回利用時に、有効化のための待ち時間（自己RoleBindingの付与など）が生じる

### Risks
- 有効化の手順を知らないユーザーが、「機能が使えない」と混乱する。未有効時のエラーは、`FAILED_PRECONDITION`と、有効化すべきサービス名を含む詳細を返す
- ワークロード機能を分類する基準（Decision 1）を、将来サービスが増えたときに誤ると、基盤に置くべきものを任意加入にしてしまう。新サービスのADRで、分類の根拠を必ず書く
- 有効化した機能が、後から`DisableService`されると、Application等が使うバケット・イメージの扱いが問題になる。無効化時の挙動は、各サービスの設計で決める（未決事項）

## Related

- [ADR-0030](0030-project-service-enablement.md): `EnableService`と`OnProjectServiceEnabled`の元の決定
- [ADR-0055](0055-notification-fanout-role-binding-instead-of-platform-admin-bypass.md): 自己申告RoleBindingパターン。通知は`CoreServiceEnabler`で常時有効
- [ADR-0057](0057-internal-project-core-service-enablement.md): 内部Projectの基盤サービスの有効化
- [ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md): 削除カスケードの宛先の確定
- [ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md): `enablement`・`depends_on`の申告契約
