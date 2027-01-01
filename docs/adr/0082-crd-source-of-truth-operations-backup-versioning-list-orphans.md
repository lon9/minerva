# ADR-0082: CRDが正であることの運用（etcdスナップショット・CEL不変検証・informer索引付きList・孤児レポート）

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0003](0003-crd-based-state-management.md)は、Application/Build/Release等をCRDとして定義しK8s（etcd）を状態の正とし、CRDとetcdの規模限界を将来のリスクとして残した。Application実行基盤ではさらに、Environment・Application・Build・Release・ConfigRevision（[ADR-0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)）・Bucketといった多くのリソースが、独自DBを持たずCRDだけで保存される。次の運用面が未設計だった。

- etcdが唯一の保存先なので、バックアップとリストアが事実上の「DBバックアップ」になる。Secret（ConfigRevisionのSecret）も含む
- CRDのスキーマを将来変更するときの互換性の扱い。Releaseなど不変であるべきフィールドをどこで守るか
- ProjectはEnvironmentごとのNamespaceに散らばるため、Project横断の一覧（例: `ListApplications(project_id)`）をどう効率よく返すか
- IAM/ProjectはPostgres、実行基盤はCRDと保存先が分かれる。バックアップから戻したとき、Postgres側で削除済みのProjectのCRDが復活しうる

制約は、省リソース優先（追加コンポーネントを避ける）、単一〜少数のK8sクラスタ前提（ADR-0003）。

## Decision

### 1. バックアップはetcdスナップショットのみとする

- etcdスナップショットを定期取得し、暗号化してクラスタ外の保管先へ置く。取得頻度・保持期間・保管先はインフラ構築側の責務とし、Helm/運用設定で持つ。SeaweedFS（同じクラスタ内）には置かない
- スナップショットにはSecretが含まれる。**etcdの保存時暗号化を必須の前提**とし（ADR-0078）、スナップショットの保管先へのアクセスを制限する
- リストア手順を`docs/guides/RUNBOOK.md`に記載し、定期的にリストアの訓練を行う。RPO（取得間隔）だけ、直近のRelease/Config/Applicationの変更を失う
- Postgresのバックアップは別の方針として扱う。CRDとPostgresは別々の時点に戻る可能性があるため、リストア後は4.の孤児レポートで不整合を確認する
- Veleroによるリソース単位のバックアップは採用しない。Environment単位の復旧が必要になった時点で再検討する。なお、Environmentの削除はNamespaceの即時削除で不可逆（[ADR-0068](0068-environment-deletion-via-hook-with-grace-period-bucket-purge.md)）、Projectの削除は論理削除の猶予期間で守られる（[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md)）
- マネージドK8sでetcdに直接アクセスできない場合は、事業者のコントロールプレーンバックアップを使う

### 2. CRDのバージョニングと不変フィールドの検証

- 本番稼働までは`v1alpha1`のままとし、追加変更を基本とする。互換性のない変更が必要になった時点で`v1`を導入し、変換webhookはそのときにだけ検討する
- CRDは`controller-gen`で生成し、Helmで**CRDを先に、コントローラーを後に**更新する。ストレージバージョンは常に1つとする
- 不変であるべきフィールドは、サービス側の検査に加えて、CRDの`x-kubernetes-validations`（CEL、`self == oldSelf`）でAPIサーバー側でも強制する。対象は、`Release.spec`、`ConfigRevision.spec`、`Application.spec.slug`（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）

### 3. Project横断のListはinformerキャッシュの索引で返す

- 全ての実行基盤CRD（Environment、Application、Build、Release、ConfigRevision）に、`paas.dev/project-id`と（Namespace-scopedなものは）`paas.dev/environment-id`のラベルを、作成するサービスが必ず付ける。付け忘れたオブジェクトは一覧に出なくなるため、e2eでラベルの存在を検証する
- 各サービスはcontroller-runtimeのキャッシュ（informer）に`project-id`の索引を持ち、一覧はキャッシュから返す。一覧のたびにAPIサーバー・etcdへ問い合わせない
- ページングはサービス側で行う。`(作成時刻, 名前)`で安定ソートし、位置を不透明なトークンで返す。`limit`の既定は50、上限は100
- 各サービスのK8s ServiceAccountは、自分が扱うCRDの種類だけに絞った最小権限とする（Secretの書き込みは`config-admin`のみ、Deployment等の書き込みは`orchestrator`のみ）
- etcdの容量は計測する。`--quota-backend-bytes`の引き上げの要否は、Phase 0で行う負荷計測（オブジェクトサイズ×想定件数）の実測で決める。使用率が70%を超えたらアラートする。履歴の増加を抑える保持ポリシーは別ADRで決める

### 4. Postgresとの不整合は孤児レポートで可視化し、自動削除しない

- `application-admin`が定期ジョブとして、CRDの`projectID`・`environmentID`をProject Serviceの現状と突き合わせ、Project/Environmentが存在しない（または削除済みの）CRDを数える。件数をメトリクス（`paas_orphan_resources{kind}`）と、レポート（ログ・将来のOperator Console）に出す
- 自動削除は行わない。誤検知で正常なテナントのリソースを消すリスクの方が大きいため、削除は運用者の判断とする
- Operator Consoleへの表示（2026-10-07決定）: `application-admin`の内部リスナーに、Operator専用の`ApplicationPlatformAdminService.ListOrphanedResources`を新設し、孤児CRDの一覧（種別・名前・クラスタ・namespace・Project/Environment ID・どちらが無いか・作成時刻）と種別ごとの総件数を返す。信頼済みシステムサービス専用の`ApplicationPlatformService`とは別サービスにし、サービスごとのガードを1種類に保つ（`is_operator` claimのみ、`CheckPermission`なし。ADR-0023）。内部Traefik entrypoint（ForwardAuth付き）にだけ載せ、公開entrypointには出さない。定期ジョブの結果をキャッシュせず**呼ばれるたびに突き合わせ**を実行する（複数レプリカ間で結果がずれず、ゲージの据え置き値と食い違う古い一覧を出さない。Operatorだけが呼ぶためコストは許容）。失敗は空の一覧ではなくエラーで返す（障害を「孤児なし」と誤認させない）。一覧は500件で打ち切り、総件数は常に全体を返し`truncated`で通知する（打ち切りは種別ごとに公平に配分し、Environmentが大量に孤児化しても他の種別が一覧から消えない）。同時呼び出しは進行中の1回の突き合わせを共有する（全クラスタのlistとProject Service問い合わせが呼び出し数だけ積み上がらない）。Consoleは参照のみで削除操作は持たない。SDK（`sdk/go/applicationplatform`、`operator.Client.ApplicationPlatform`）・CLI（`minerva-operator orphaned-resources list`）・MCP（Operator向けリスナーのみのツール`application_platform_admin_list_orphaned_resources`）にも同じRPCを出す。**前提条件（運用）**: このガードは内部リスナー（:8096）に届くヘッダー（`X-Minerva-Principal-Operator`）を信頼するため、`application-admin`の:8096へはTraefik（内部entrypoint）からのingressだけを許すNetworkPolicyが必要（他のadmin系サービスの内部リスナーと同じトラスト・モデルで、現状application-adminにはNetworkPolicyが無い。Helm chart化時に追加する）
- BucketのCRDはPlatformクラスタにあり`application-admin`が読めないため、`storage-admin`が同じ間隔で突き合わせる（2026-12-23決定）。`paas_orphan_resources{kind="Bucket"}`とWARNログだけで、自動削除もOperator Consoleの一覧も無い。`storage`に許すのは`FindMissingResources`の呼び出しだけで、Kubernetesの権限は増えない。
- 突き合わせのため、Project Serviceの`ProjectPlatformService`にバッチ存在確認RPCを新設する（2026-09-30決定）。project_id/environment_idの集合（1リクエスト数百件まで、超過分はクライアントが分割）を受け取り、存在しないID・削除済みIDのみを返す。名前・作成者などは返さない。ガードは`GetProjectState`と同じ`requireTrustedSystemService`。`GetProjectState`は存在しないIDを`deleted=false`で返す設計（存在の有無を判別させない）のため、リストア後にProject自体が消えたケースを検出できず流用しない。既存の`ListProjects`は呼び出し元の権限範囲に限られるため代用しない。存在の有無を返すことになるが、信頼済みシステムサービスに限定することで許容する

## Alternatives Considered

### Alternative 1: etcdスナップショット＋Velero
- **Pros**: Environment単位など細かい粒度で戻せる
- **Cons**: Veleroの運用と外部ストレージが必要になり、省リソース方針に反する
- **Why not**: 単一クラスタ前提では、クラスタ全体を戻せれば足りる。必要になってから追加する

### Alternative 2: 不変検証をサービス側の検査だけにする
- **Pros**: 実装が単純
- **Cons**: サービスを経由しない直接のCRD書き込み（運用者の操作・バグ）で不変であるべきフィールドが変わりうる
- **Why not**: Rollbackの正しさ（Releaseの不変性、ADR-0071/0078）を、APIサーバー側でも保証したい

### Alternative 3: Listのたびにクラスタ全体をAPIサーバーへ問い合わせる
- **Pros**: キャッシュのメモリが要らない
- **Cons**: 一覧のたびにAPIサーバー・etcdへ負荷が掛かり、Project数に比例して遅くなる
- **Why not**: 参照が読み取り中心なので、キャッシュ索引の方が効率が良い

### Alternative 4: 孤児を自動削除する
- **Pros**: 運用の手間がない
- **Cons**: 誤検知（Project Serviceの一時的な不整合等）で正常なテナントを消しうる
- **Why not**: 誤削除の影響が大きく、fail-safeを優先する

## Consequences

### Positive
- 追加コンポーネントなしで、DBバックアップに相当する復旧手段が定まる
- 不変フィールドがAPIサーバー側で守られ、Rollbackの正しさの根拠が強くなる
- Project横断のListが、Project数が増えてもAPIサーバーへの負荷なしで返せる
- リストア後の不整合が見える

### Negative
- リストアの粒度がクラスタ全体で、直近の変更（RPOぶん）を失う
- 各サービスのキャッシュのメモリが、対象のCRD件数に比例して増える
- CELの不変検証は、将来のスキーマ移行を難しくする（不変フィールドの変更は`v1`導入時の移行作業になる）

### Risks
- リストアで実行基盤だけが過去に戻り、Postgres（Project/IAM）と時点がずれる。孤児レポートで検出するが、逆方向（CRDにあるべきProjectのリソースが消える）は検出できない。リストア訓練でこのずれの扱いを確認する
- スナップショットにSecretが含まれる。保管先の暗号化とアクセス制御が不十分だと、全テナントのSecretが漏れうる
- ラベルの付け忘れで一覧に出ないオブジェクトが生じる。e2eの検証と、Orchestratorが検出して`Ready=False`にする補償を検討する
- etcdの容量上限（既定2GiB、推奨上限8GiB）に、Release/Build等の履歴の増加で到達しうる。保持ポリシー（別ADR）が前提

## 更新（2026-11-20、OPS-02・DES-05。DOC-03）

決定1のスナップショット取得は、`deploy/helm/etcd-snapshot`（1時間ごとのCronJob。暗号化してクラスタ外のS3互換バケットへ直接書き、保持期間を超えたものを消す）で自動化した。RPO/RTOと保存先は[ADR-0137](0137-per-store-rpo-rto-and-backup-destinations.md)。**未了**: 本番の適用例（OPS-01）、スナップショットの鮮度アラート、復元の通し（TST-04）。

2026-12-25: k3s（組み込みetcd 3台）での取得と復元を、手元の使い捨てクラスタで通した（R-05、[Runbook](../guides/runbook/application-execution.md)）。巻き戻す時は、k3sだけでなくコンテナも止める。動き続けたコントローラーは、復元後の変更に気づかない。本物のデータ量と、Postgresと合わせた復元は未了。

復元訓練が済むまでは、Risksの「Postgresとの時点のずれ」の扱いは未確認のまま。
