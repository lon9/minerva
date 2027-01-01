# ADR-0085: 非HTTPワークロード: worker種別のApplicationとK8s batchに乗るJob CRD

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Application/Release/Orchestratorの設計は、HTTPで公開するワークロードだけを前提にしていた。`Release.spec.container.port`が必須で、`ApplicationReconciler`はService・Traefik `IngressRoute`・Flagger `Canary`を必ず生成する（[application-execution-design.md](../design/application-execution-design.md) 3.4章・5章）。次のワークロードが表現できない。

- 常駐するが公開しないもの（キューの消費者などのworker）
- 終了する実行（バッチ処理、DBマイグレーション、cronによる定期実行）
- TCPで公開するもの

公開経路は、HTTP専用の`apps` entryPoint（[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)）に閉じている。省リソース方針に沿い、CRDとコントローラーの増加は最小にする。

## Decision

### 1. worker: `Application.spec.kind: web | worker`

- `kind`の既定は`web`で、作成後は変更できない
- `worker`は、Deploymentとサービスアカウント、HPAだけを生成する。Service・IngressRoute・Flagger Canary・既定ホスト名（`Application.status.hostname`）・`slug`の一意性チェックは不要になる
- `Release.spec.container.port`は`web`では必須、`worker`では指定不可とする（後に[ADR-0177](0177-worker-applications-may-declare-an-internal-tcp-port.md)で、`worker`でも任意とした）。`rolloutStrategy.type`は`worker`では`RollingUpdate`のみとし、`Canary`・`BlueGreen`は`CreateRelease`で`INVALID_ARGUMENT`にする（トラフィックの重み付けと成功率メトリクスが前提のため）
- Probeに`type: exec`を追加する（gVisorで動作する）。`worker`のreadinessProbeは省略可能で、省略時はPodのRunningを準備完了とみなす
- スケーリングはHPAのcpu/memoryのみ（キュー長などのカスタムメトリクスはYAGNI）。NetworkPolicyは既定のまま（宛先のServiceがないためTraefikからは到達しない）。egressの許可は`web`と同じ

### 2. Job: 別のNamespaced CRD

- `Job`は定義だけを持つ。可変で、`Application`と同様に更新できる。
  ```yaml
  apiVersion: paas.dev/v1beta1
  kind: Job
  metadata: {name: <job-id>, namespace: env-<environment_id>, labels: {paas.dev/project-id, paas.dev/environment-id}}
  spec:
    displayName: string
    buildRef: string                # イメージはBuild経由（Releaseと同じ参照経路）
    container: {command: [string], args: [string], env: [{name, value}]}   # portなし、非機密のリテラルのみ
    configRef: string               # 任意。ConfigRevision（ADR-0078）
    resources: {requests: {cpu, memory}, limits: {cpu, memory}}
    schedule: string                # 任意。5フィールドのcron式（UTC）。省略なら手動実行専用
    concurrencyPolicy: Forbid | Allow   # 既定Forbid。Replaceは採らない
    startingDeadlineSeconds: int32  # scheduleありのとき必須の有限値（既定60、スパイク項目13）。未指定を許さない
    activeDeadlineSeconds: int32    # 既定3600、上限21600
    backoffLimit: int32             # 既定0、上限6
  status: {conditions, lastScheduleTime, lastSuccessTime}
  ```
- 手動実行は`RunJob` RPCで行う。実行は何度でも作れる
- 実行の実体はK8sネイティブの`batch/v1`に任せる。`JobReconciler`が、`schedule`があれば`CronJob`、`RunJob`ごとに`Job`を生成する。cronの評価は自前で行わない。最短の実行間隔は1分とする
- 実行履歴は`batch/v1` Jobそのものとし、`successfulJobsHistoryLimit`・`failedJobsHistoryLimit`は各10件、手動実行のJobは`ttlSecondsAfterFinished`（既定7日）で消す。`ListJobRuns`は、`paas.dev/job-id`ラベルでinformerキャッシュから返す。実行履歴は揮発とし、[ADR-0082](0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)のetcdスナップショットからの復旧対象とは考えない
- Podの隔離・Quotaは[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)に従う。gVisor必須・PSS restricted・NetworkPolicy・Environmentの`ResourceQuota`（BuildとApplicationのPodと共有）を、`web`と同様に適用する
- Workload Identityは、`Application`・`Function`と同じ仕組みで`Job`にも持たせる（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）。当初の実装は`Job`のPodに資格情報を何も渡していなかったが、これは設計上の判断ではなく`Application`側の仕組みを写さなかっただけで、理由はADRにも設計文書にも残っていない。
  - `JobReconciler`が`Job`ごとに専用の`ServiceAccount`（名前は`<job-id>`、自動マウントなし、`Job`をownerとする）を作り、各実行のPodにそれを指定して、audience付きのprojected tokenを`Application`と同じパスにマウントする。手動実行の`batch/v1` Jobと`CronJob`のテンプレートの両方に付く。Podにはambientな`ServiceAccount`トークンを渡さない
  - `Application`・`Function`と同じ`MINERVA_API_URL`・`MINERVA_PROJECT_ID`・`MINERVA_ENVIRONMENT_ID`を注入する（`platformEnv`）。トークンの交換先を示すため、トークンとセットで必要になる
  - 既定は無権限（fail-closed）。`CreateWorkloadIdentityBinding`に`job_id`を加え（`application_id`・`function_id`と排他）、IAMが`Job`の所有を確認してから、subject `system:serviceaccount:env-<environment_id>:<job-id>`を束縛する。ロールは`RoleBinding`で別に与える
  - 同じNamespaceに`Application`・`Function`・`Job`が同居し、`ServiceAccount`名（subject）は各ワークロードのIDそのものになるが、IDは`pkg/workloadid`が`app-`・`fn-`・`job-`の別々の接頭辞で採番するため、種別をまたいで衝突しない。名前の一意性を確かめる処理は足さない
  - 長時間の実行（最大6時間）では、kubeletがprojected tokenを更新する。Hydraは交換済みのトークンを一度しか受け付けないため、Job側のコードは更新後のファイルを読み直す必要がある
  - Build Podと、Functionのスケジュール用invoker `CronJob`はこの対象に含めない。前者は信頼できないビルドコードを動かすため資格情報を持たせない。後者はプラットフォームのinvokerで、呼ばれる側のFunctionがトークンを持つ
- `Job`が参照する`buildRef`は、[ADR-0083](0083-release-build-retention-gc-and-build-limits.md)のBuild保持の対象に加える（Releaseに加えて、`Job`が参照するBuildも削除しない）
- Project削除時の後始末は、`OnProjectDeleted`フック経由のEnvironment単位のNamespace削除に含まれる。`Job`にApplicationへのownerReferencesは付けない
- ログは、Job由来のPodに`paas.dev/workload-kind=job`・`paas.dev/workload-id=<job-id>`ラベルを付け、Workload Observability（[ADR-0079](0079-workload-observability-service-victorialogs-and-fixed-metrics.md)）の既存のラベル規約に載せて収集対象に含める（`paas.dev/job-id`は実行の一覧用のラベルとして別に付ける）。`workload_kind=job`のメトリクスの固定PromQLはv1では用意せず、ログのみとする

### 3. TCP: スコープ外

TCPの公開には、ポートごとのentryPointまたはLBが必要で、HTTP専用の`apps` entryPointの前提が変わる。カスタムドメイン・Routing Serviceの再設計と一緒に扱うため、本ADRでは決定しない。ただし、公開しないクラスタ内のTCPポートだけは、[ADR-0177](0177-worker-applications-may-declare-an-internal-tcp-port.md)でworkerに足した。

## Alternatives Considered

### Alternative 1: すべてApplicationに寄せる（`kind: web | worker | cron`）
- **Pros**: CRDが増えない
- **Cons**: Cronの実行履歴・再試行・同時実行の概念がApplicationに混ざり、ロールアウト（Release/Flagger）とライフサイクルが食い違う
- **Why not**: 終了する実行と常駐するワークロードは、ライフサイクルが本質的に異なる

### Alternative 2: `JobRun` CRDを新設する
- **Pros**: 各実行を不変のCRDとして持てる。Job定義のスナップショットを記録でき、履歴を独立に管理できる
- **Cons**: CRDとreconcilerが増え、履歴の保持ポリシーを自前で実装する必要がある
- **Why not**: `batch/v1` Jobが実行の状態・再試行・保持を既に持つ。履歴は揮発でよいという要件に対し、省リソース方針と釣り合わない

### Alternative 3: JobがApplicationの現行Releaseに追従する
- **Pros**: DBマイグレーション等で「本番と同じイメージ」を自然に使える
- **Cons**: Jobの実行がApplicationのデプロイ状態に依存し、実行時点でイメージが変わる。参照が複雑になる
- **Why not**: `buildRef`の直接指定なら参照が単純で、必要な場合はCLI/SDKが現行Releaseのbuildを解決して渡せる

### Alternative 4: workerだけ対応し、Cron/Jobもスコープ外にする
- **Pros**: 最小
- **Cons**: マイグレーションや定期実行が必要になった時点で再設計になる
- **Why not**: `batch/v1`に乗せれば追加コストが小さい

## Consequences

### Positive
- workerがService・Ingress・Canaryなしで動き、公開しない常駐処理が表現できる
- Cron/Jobは、K8sネイティブのcron評価・再試行・履歴の保持を再利用でき、自前のスケジューラを持たない
- 新規のCRDは`Job`の1つのみ

### Negative
- 実行履歴は揮発で、保持上限を超えた古い履歴は残らない（長期の履歴が必要になれば、別途監査ログや通知へ出す）
- `web`と`worker`でスキーマの検証ルールが分岐し、`CreateRelease`のバリデーションが増える
- `Job`もBuild保持の参照元に加わるため、Buildの後始末が確認する参照元が1種類増える

### Risks
- Jobの実行がEnvironmentのQuotaを使い切ると、アプリのロールアウトやBuildが`QuotaExceeded`になりうる。Environmentごとの同時実行の上限をQuotaで抑えることになり、値は実測で調整する
- gVisorでの`exec`プローブの挙動は検証済み（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目2）。CronJobの`startingDeadlineSeconds`は項目13で検証した。`Forbid`で重複は起きず、コントローラー停止後は最新の未実行1回だけが期限内なら実行される。`startingDeadlineSeconds`は必須の有限値とし、`Forbid`は期限内なら前回完了後に遅れて実行する。ノードの時計ずれは未検証（kindでは模擬できない）
