# ADR-0068: Environment削除時のNamespace・バケットは猶予期間付きのOnEnvironmentDeletedフックで後始末する

**Date**: 2026-09-28
**Status**: accepted (バケット関連部分は [ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md) で置き換え。Namespaceの即時削除と`OnEnvironmentDeleted`フックは有効)
**Deciders**: lon9, Claude

## Context

[ADR-0059](0059-environment-crd-for-namespace-bootstrap.md)は、Project Serviceの`DeleteEnvironment`/`DeleteProject`（Environmentのカスケード削除）からEnvironment CRD・Namespace・バケットを消す経路を未決定のまま残していた。Project Serviceは「K8sに一切触れない」という既存の不変条件（[project-service-design.md](../design/project-service-design.md)、ADR-0059で踏襲）を持つため、Project Service自身がNamespace・バケットを直接削除することはできない。

バケットにはテナントのデータが残っているため、即時削除すると誤操作（誤ったDeleteProject）からの復旧余地がなくなる。

## Decision

### 1. `OnEnvironmentDeleted`フックでApplication Serviceへ通知する

Project Serviceに、[ADR-0030](0030-project-service-enablement.md)の`ServiceOperatorService`と同型のフック機構を追加する。`DeleteEnvironment`成功後（`DeleteProject`のカスケードを含む）、登録済みの信頼済みシステムサービスへ`OnEnvironmentDeleted(environment_id, project_id)`を通知する。Application Serviceがこの通知を受ける側になる。

> **2026-10-05 実装時の補足**: 通知は`DeleteEnvironment`の「成功後」ではなく、Environment行を消す**前**に行う。通知が失敗したら行を残してエラーを返し、冪等なフックを呼び直せるようにする（行を先に消すと再試行の手段が無くNamespaceが孤児になる）。Namespaceの削除は、Application ServiceがEnvironment CRDを消し、Orchestratorの`EnvironmentReconciler`がfinalizerで行う（Application ServiceにNamespace削除権限を与えないため）。

> **2026-11-14 補足（IMP-08）**: 通知先はApplicationだけではない。Environment CRDを作るサービス（application、database、function、config）のどれかが有効なProjectでは、CRDとNamespaceを消すのはApplication Serviceだけなので、Applicationが無効でも通知する。Databaseが有効なら**先に**Database Serviceへ通知する（Application Serviceが最後）。Database Serviceの`OnEnvironmentDeleted`は、保護つきDatabaseがあれば全体を拒否し（FailedPrecondition。他のDatabaseも消さない）、無ければDatabaseごとに墓標を残さない印を付けて削除し、クォータを返し、バックアップの期限を設定する。Namespaceごと消えるDatabaseは`DeleteDatabase`を通らないので、ここで同じ後始末を行う。拒否や失敗はそこで止め、Environment行を残して再試行できるようにする（どのフックも冪等）。Application Serviceは、EnvironmentのクラスタをProject Serviceに問い合わせず、全ワークロードクラスタを探して見つける（問い合わせの認可に使う `project.environment.reader` はApplicationを有効にしたときだけ付くので、Applicationを有効にしていないProjectでは削除が `PermissionDenied` で止まった）。

> **2026-12-23 補足**: `OnEnvironmentDeleted` に `cluster_id`（ProjectのワークロードクラスタID、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）を足し、Application Serviceはそのクラスタだけを参照する。上の「全ワークロードクラスタを探す」はやめた。関係の無いクラスタが停止しているだけで削除が失敗していたためである。所属クラスタは作成後に変わらない（`projects.cluster_id` を更新する経路は無い）。所属クラスタや通知先に届かないときは、Project Serviceが `UNAVAILABLE` を返して行を残す。

> **2026-11-14 決定（DES-15）**: Environmentの削除に猶予（削除予定の状態で残して取り消せるようにする）は**設けない**。保護つきDatabaseがあれば拒否する（上記）ことで、取り返しのつかない削除を防ぐ。Project削除も猶予なし（[ADR-0118](0118-database-backup-pitr-via-barman-cloud-plugin-to-storage-system-bucket.md)）で、同じ扱いにそろえる。

### 2. Namespaceは即時削除、バケットは猶予期間を置く

Application Serviceの`OnEnvironmentDeleted`ハンドラは、Environment CRDに削除をマークする（`deletionTimestamp`によるfinalizer経由の通常のK8s削除、またはEnvironment CRD自体の即時削除）。

- **Namespace**: 即時削除でよい。配下のApplication/Build/Release CRDおよびそれらが生成したワークロードは、Namespace削除に伴うK8sのガベージコレクションで消える
- **バケット**: 即時削除しない。`EnvironmentReconciler`はEnvironment CRD削除時のfinalizerでバケットを直接パージせず、`status`に`bucketPendingDeletionAt`（既定7日後）を記録する。別途の定期スイープ処理（Orchestrator内の定期requeue、またはCronJob）が猶予期間経過後に実際にSeaweedFS上のバケットをパージする

猶予期間の具体値（既定7日）は運用上の調整余地を残す設定値とし、実装時にコード上の定数として明示する。

## Alternatives Considered

### Alternative 1: 猶予期間を置かず即時削除する
- **Pros**: reconcilerのロジックが単純（finalizerでバケットを即座にパージするだけ）
- **Cons**: 誤操作による`DeleteProject`でテナントデータが即座に失われ、復旧不可能になる
- **Why not**: データ消失の不可逆性というリスクの大きさに対して、猶予期間を置くコスト（定期スイープの実装）は小さい

### Alternative 2: Project Service自身がK8s・SeaweedFSを直接操作して削除する
- **Pros**: フック機構を新設せず、Project Service内で完結する
- **Cons**: ADR-0059で確立した「Project ServiceはK8sに触れない」という不変条件を破る
- **Why not**: 既存の設計方針を優先する。フック機構（`OnEnvironmentDeleted`）は[ADR-0030](0030-project-service-enablement.md)で既に確立済みのパターンであり、新しい連携方式を増やすコストが小さい

### Alternative 3: 猶予期間を無期限にし、削除は運用者の手動操作のみで行う
- **Pros**: 誤削除のリスクが最小
- **Cons**: 削除されないバケットが際限なく溜まり、ストレージコストが増え続ける。運用上の削除忘れリスクが高い
- **Why not**: 有限の既定猶予期間（自動パージ）と手動介入（猶予期間中の復旧）を両立する方が運用上健全

## Consequences

### Positive
- 誤操作からの復旧余地が生まれる（猶予期間中はバケットのデータが残る）
- 既存のフックパターン（[ADR-0030](0030-project-service-enablement.md)）を再利用でき、新しい連携方式を増やさない
- Project Serviceの「K8sに触れない」という不変条件を維持できる

### Negative
- Namespace削除とバケット削除のタイミングが分かれ、`EnvironmentReconciler`にfinalizer・定期スイープという新しいロジックが増える

### Risks
- スイープ処理の実装漏れでバケットが永久に残り続ける可能性がある。監視・アラートの要否は実装時に検討する
- finalizerロジックの不備で猶予期間中に誤って本来消すべきでないバケットまで消してしまうリスクがあるため、削除対象の絞り込みロジックをTDDで網羅する

## Related

- [ADR-0030](0030-project-service-enablement.md): `OnEnvironmentDeleted`フックの踏襲元パターン
- [ADR-0059](0059-environment-crd-for-namespace-bootstrap.md): 本ADRが解決する未確定事項の出所、Project Serviceの不変条件
- [ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md): バケット作成主体（EnvironmentReconciler）との対称性
