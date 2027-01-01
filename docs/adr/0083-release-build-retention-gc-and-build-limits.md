# ADR-0083: Release/Buildの履歴保持とGC、イメージタグの後始末、Buildの実行上限

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Release・Build・ConfigRevisionは、CRDとしてetcdにのみ保存される（[ADR-0003](0003-crd-based-state-management.md)、[ADR-0082](0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)）。履歴は放置すると際限なく増え、etcdの容量上限（ADR-0082 Risks）とレジストリの容量に到達する。既存の設計には次の穴があった。

- Releaseの世代保持は、[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)が世代ごとのDeploymentを持たなくしたことで「無効化」されただけで、Release CRD自体の保持ポリシーはない。ConfigRevisionの保持は[ADR-0078](0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)で決めたが、ReleaseとBuildはない
- Rollbackは「イメージはzotに残る」ことを前提にしている（[application-execution-design.md](../design/application-execution-design.md) 5章）が、レジストリにはタグの保持ポリシーがなく、容量クォータもスコープ外である（[container-registry-design.md](../design/container-registry-design.md)）。`registry-admin`はReleaseを知らず、参照整合性も検知しない
- `DeleteApplication`はApplication CRDを削除するだけで、Deployment等のワークロードはownerReferences経由のK8s GCで消えるが、Release・Build CRDにはownerReferencesがなく、Application削除後も残り続ける
- Buildの同時実行数・タイムアウト・Podのリソースが未定義で、Build PodはEnvironmentのResourceQuota（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）をアプリのPodと共有する

## Decision

保持・上限の値はすべてプラットフォーム設定で持ち、テナントは変更できない。以下の値は出発点であり、実測で調整する。

### 1. Releaseの保持

- 各Applicationについて、`activeReleaseRef`、`RollingOut`のRelease、および作成順で直近10件（`RELEASE_RETENTION_COUNT`、既定10）を残し、それより古い`Superseded`・`Failed`のReleaseを削除する。現在反映中の`currentReleaseRef`は必ず残す
- 削除はOrchestratorの`ApplicationReconciler`が、reconcileのたびに行う。Releaseは不変なので、削除しても他のRelease・Applicationに影響しない
- Rollbackで戻れるのは、保持されているReleaseまでとする

### 2. Buildの保持とイメージタグ・ログの後始末

- 保持中のReleaseが`buildRef`で参照しているBuildは削除しない。`Job`（[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)）が`buildRef`で参照しているBuildも同様に削除しない。`FunctionVersion`（[ADR-0109](0109-function-model-immutable-versions-http-contract-and-limits.md)）が`buildRef`で参照しているBuildも同様に削除しない
- それ以外の完了済み（`Succeeded`/`Failed`）Buildは、完了から7日（`BUILD_UNREFERENCED_TTL`、既定7日）で削除する
- 削除は`build-controller`が行う。削除の直前に、キャッシュを通さずAPIサーバーへ直接、Releaseの`buildRef`参照を再確認する。`CreateRelease`は作成後にBuildの存在を再確認し、失敗した場合はそのReleaseを`Failed`にする（削除との競合の補償）
- pushコンテナが付けるタグは`build-<build_id>`とする。Buildを削除するとき、当該Buildが自分で押したタグだけを、`registry-admin`の`DeleteTag`で削除する。利用者が別に付けたタグや、`source.type=image`（`existingImage`）のBuildが指す外部のイメージは削除しない。タグを失ったマニフェストの回収はzotのGCに任せる
- Buildのログ（内部システムバケットのオブジェクト、`Build.status.logsRef`）は、Buildのfinalizerで削除する
- finalizerは、後始末の失敗（レジストリ・Storageの障害等）が一定時間（既定5分）続いた場合は、finalizerを外して削除を進める。Environment削除のNamespaceが`Terminating`のまま詰まるより、後始末が漏れる方を許容する。漏れた件数をメトリクス（`paas_build_cleanup_leaked_total`）に出す

### 3. Application削除のカスケード

`Release`と、`spec.applicationRef`を持つ`Build`に、ApplicationへのownerReferencesを付ける。`DeleteApplication`でK8sのGCがReleaseとBuildを消し、Buildのfinalizerが2.の後始末を行う。`applicationRef`のない単体Buildには適用せず、2.のTTLで消える。

### 4. Buildの実行上限

| 項目 | 既定値 | 設定 |
|---|---|---|
| Environmentあたりの同時実行 | 2 | `BUILD_CONCURRENCY_PER_ENV` |
| クラスタ全体の同時実行 | 10 | `BUILD_CONCURRENCY_GLOBAL` |
| Environmentあたりの待ち＋実行の合計上限 | 20（超過した`TriggerBuild`は`RESOURCE_EXHAUSTED`） | `BUILD_MAX_QUEUED_PER_ENV` |
| タイムアウト | 30分（`Build.spec.timeoutSeconds`で短縮可、上限60分） | `BUILD_TIMEOUT_DEFAULT`/`BUILD_TIMEOUT_MAX` |
| Build Podのrequests | 500m CPU / 1Gi メモリ | `BUILD_POD_REQUESTS` |
| Build Podのlimits | 2 CPU / 4Gi メモリ / 一時ストレージ10Gi | `BUILD_POD_LIMITS` |

- 同時実行数を超えたBuildは`Pending`のまま、作成順（FIFO）に待つ。タイムアウトはPodの`activeDeadlineSeconds`で強制し、超過した場合は`Failed`（reason: `Timeout`）とする
- Build PodはEnvironmentのResourceQuotaを、アプリのPodと共有する。Quota不足の場合はBuildが`Pending`のまま`QuotaExceeded`のconditionを持つ
- 重複排除・優先度・Project間の公平なスケジューリングはv1で行わない

### 5. 計測

各CRD種別の件数を、キャッシュから`paas_crd_objects{kind}`として出す（ADR-0082のetcd容量の計測に使う）。

## Alternatives Considered

### Alternative 1: 保持ポリシーを設けず、運用者が手で消す
- **Pros**: 実装が要らない
- **Cons**: etcdとレジストリの容量が単調に増え、運用に依存する
- **Why not**: ADR-0082のetcd容量の前提が満たせない

### Alternative 2: Releaseを保持数ではなく期間で消す
- **Pros**: 時間で予測しやすい
- **Cons**: 更新頻度の高いApplicationで件数が膨らみ、更新の少ないApplicationでRollback先が消える
- **Why not**: Rollback先の確保は件数で守る方が安定する

### Alternative 3: イメージの削除をレジストリのタグ保持ポリシー（zot）に任せる
- **Pros**: `build-controller`が削除しなくて済む
- **Cons**: zotはReleaseを知らないので、参照されているイメージを消しうる
- **Why not**: 参照判定を知っているBuild側で消す方が安全

### Alternative 4: ownerReferencesを使わず、DeleteApplicationで明示的に子を削除する
- **Pros**: 削除の順序を制御できる
- **Cons**: Orchestrator/サービスに削除ロジックが増える
- **Why not**: ADR-0071/設計書の「削除専用のロジックを持たせない」方針を踏襲する

## Consequences

### Positive
- etcdの件数の上限が、Applicationあたり（Release約10件＋Build）で見積もれるようになり、ADR-0082の前提を満たす
- 不要なイメージのタグが消え、zotのGCで容量が回収される
- Application削除でReleaseとBuildが残り続けない
- Buildの暴走（無限ループ、同時実行の集中）が上限で抑えられる

### Negative
- Rollbackで戻れるのは直近10件までで、それより古い世代には戻れない
- Build Podがアプリの資源（Quota）を消費し、Build中はアプリのスケールアウトが制約される
- 同時実行の上限により、ビルドが混むと待ち時間が伸びる。Project間の公平性は保証しない

### Risks
- Build削除と`CreateRelease`の競合で、参照先を失ったReleaseができうる。削除直前の直接読み取りと、`CreateRelease`後の再確認で塞ぐが、競合のテストで固定する
- finalizerを期限で外すため、後始末が漏れてタグやログのオブジェクトが残りうる。メトリクスで検知し、定期的な照合（未参照タグの検出）は将来課題とする
- レジストリの容量クォータはスコープ外のままなので、利用者が直接pushしたイメージは本ADRの対象外で増え続ける
- 保持値が小さすぎるとRollbackできる範囲が狭まり、大きすぎるとetcd・レジストリを圧迫する。実測（ADR-0082のPhase 0計測）で調整する
