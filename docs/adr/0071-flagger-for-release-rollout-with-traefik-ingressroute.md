# ADR-0071: Release Serviceのロールアウトは最初からFlaggerに委譲し、テナントIngressはTraefik IngressRoute、メトリクスはPrometheus形式に統一する

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md)はv1のロールアウトをプレーンK8sで自前実装し、Flaggerを「却下ではなく先送り」（Alternative 3）とした。その根拠は「Deployment/Serviceの構造を変えないため、将来Flaggerへ移行しても自前state machineを薄い委譲に置き換えるだけで済む」という点だった。

この前提は成り立たない。

- FlaggerはターゲットDeploymentを`<name>-primary`に複製し、元のDeploymentを0にスケールして自分で管理する。ADR-0060の「世代ごとにDeploymentを持つ」構造とは所有権が衝突する
- Rollbackを`activeReleaseRef`の巻き戻しで実現する現設計は、Flagger配下では旧pod templateへの書き戻しがそのまま新たなrolloutとして扱われる
- `Release.status.currentStep`/`stepStartedAt`はFlagger CanaryのstatusとSSoTが二重になる
- HPAは、Flaggerがprimary用HPAを自前で作るため、「ApplicationReconcilerがweightからcanary側レプリカ数を直接計算する」方式と両立しない

つまりFlaggerへの移行は構造の作り直しであり、自前state machine・HPA連携ロジック・そのテストは移行時に捨てることになる。自動Canary分析・自動ロールバックは将来必要になる前提で議論しており、最初から導入するほうが総コストが小さい。

また、調査（2026-09-29）で次の前提が未整備と分かった。

- テナントのトラフィック経路が未確定。設計書はIngressを「Orchestratorが機械的に生成する」としか書いておらず、ingressClassもTraefik利用も明記がない（[ADR-0002](0002-traefik-as-edge-gateway.md)はコントロールプレーンのEdge Gatewayとしての決定）
- Prometheusは正規のメトリクスバックエンドだが、見ているのはコントロールプレーン各サービスの`/metrics`のみ。Traefikのメトリクスはローカル設定ではOTLP/gRPCでCollectorへ送る構成で、Flaggerの組み込みメトリクス（Prometheusクエリ）が読める形ではない
- 本番K8sへのPrometheus展開は未完了（[observability-implementation-todo.md](../todo/observability-implementation-todo.md) Phase 8）

## Decision

1. **ロールアウトはFlaggerに委譲する。** Applicationごとに1つのDeployment（`<application-id>`）とFlagger `Canary` CRDを生成し、Orchestratorは自前のロールアウトstate machineを持たない。Argo Rollouts・Knative Servingは引き続き却下する（ADR-0060の判断を維持）
2. **テナントのトラフィックはTraefikを通す。** OrchestratorはIngressではなくTraefik `IngressRoute`を生成し、Flagger（`provider: traefik`）が管理する`TraefikService`の重み付けを参照させる。カスタムドメイン等はRouting Service（スコープ外）のまま
3. **Traefikのメトリクスを、既存のOTLP送信に加えてPrometheus形式でも公開する。** Prometheusがスクレイプし、FlaggerはこのPrometheusを参照する
4. **`MetricTemplate`はプラットフォーム側で固定する。** テナントはCanary分析の有無と、許容される範囲内のしきい値しか選べない。任意のPromQLは書かせない（他テナントのメトリクス参照を防ぐ）
5. **Rollbackは分析をスキップして行う。** `activeReleaseRef`を旧Releaseへ戻し、Orchestratorが旧ReleaseのpodTemplateをDeploymentへ書き戻す際、`Canary.spec.skipAnalysis`を用いて新規Canary分析を経ずに昇格させる。旧世代Deploymentの保持（ADR-0060の既定3世代）は廃止し、Releaseとzot上のイメージからの再作成で戻す

Release CRDの変更:
- `rolloutStrategy.canarySteps`は`[{weight}]`のみとし、`pauseSeconds`はFlaggerの`analysis.interval`に集約する
- `Release.status.currentStep`/`stepStartedAt`は廃止。`status.phase`と`trafficPercentage`は、Orchestratorが所有するCanary CRDのstatus（`phase`/`canaryWeight`）から写像する
- 追加: `rolloutStrategy.analysis`（`enabled`、プラットフォーム定義のプロファイル名）

### マルチクラスタ（2026-10-06追記、[ADR-0099](0099-multi-cluster-observability-data-stays-in-workload-clusters.md)）

各ワークロードクラスタのFlaggerは、自クラスタのPrometheusを`__PROMETHEUS_ADDRESS__`として使う。MetricTemplate自体は変わらず、置換値がクラスタごとに変わる。

## Alternatives Considered

### Alternative 1: ADR-0060の維持（プレーンK8s自前実装、Flaggerは後日）
- **Pros**: v1で追加コントローラ・Prometheus依存が要らない
- **Cons**: 自動分析・自動ロールバックが必要になった時点でDeploymentモデルごと作り直しになる。自前実装（レプリカ比率Canary、state machine、HPA連携）は捨て実装になる。Canaryの流量がレプリカ数で量子化される
- **Why not**: 「移行は薄い委譲で済む」というADR-0060の前提が誤りだった。移行が前提なら二度作るほうが高い

### Alternative 2: BlueGreenだけ自前、CanaryだけFlagger
- **Pros**: BlueGreenの旧世代保持による高速Rollbackを残せる
- **Cons**: Applicationごとに2種類のDeploymentモデル（世代別Deploymentと単一Deployment）が混在し、Reconcilerの分岐とテストが倍になる
- **Why not**: 複雑さが省リソース・単純化の方針に反する。RollingUpdate・BlueGreen・CanaryのいずれもFlagger側の機能で賄える範囲に統一する

### Alternative 3: Traefik以外のIngress Controller + Flagger
- **Pros**: テナントIngressをTraefik CRDに縛らない
- **Cons**: ADR-0002で導入済みのTraefikに加えてもう1つIngress Controllerを運用することになり、メトリクス・認可連携も二重になる
- **Why not**: 省リソース方針に反する。Flagger自体がTraefikをサポートしている

### Alternative 4: 任意のPromQL（`MetricTemplate`）をテナントに開放する
- **Pros**: テナントが独自の成功指標でCanary判定できる
- **Cons**: PromQLは他テナントのメトリクスにも到達でき、分離を破る。検証の実装コストが高い
- **Why not**: v1では過剰。固定プロファイルで十分で、必要になれば別ADRで拡張する

## Consequences

### Positive
- 流量制御がTraefikの重み付けになり、レプリカ数による量子化が解消する
- 自前state machine・`currentStep`/`stepStartedAt`・HPAのweight連動ロジックが不要になり、Orchestratorの実装とテストが小さくなる
- 自動Canary分析・自動ロールバックがv1から使える
- Flaggerのメモリは約24MBで、省リソース方針に収まる

### Negative
- テナントIngressがTraefik CRD（`IngressRoute`）に依存する。Ingress標準リソースではなくなる
- Prometheus（本番展開、Traefikのスクレイプ設定）が前提インフラになる。Observability Phase 8のHelm展開が未完了のため、Flaggerの本番導入はこれに依存する
- Rollbackが旧Deploymentの即時切替ではなく、Podの再作成を伴う。復旧時間が延びる
- Orchestratorの動作がFlaggerの内部挙動（primary複製、spec変更検知、`skipAnalysis`の扱い）に依存する

### Risks
- **Rollback時の`skipAnalysis`の順序**: 実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目6）。順序を問わず分析は飛ばされる。ただし`skipAnalysis: true`は`Succeeded`後も残り次のreleaseも無検証で昇格するため、Rollback完了後に`false`へ戻す必要がある。進行中の別rolloutも無検証で昇格させる
- **Traefik連携の機能範囲**: 実機で検証した（2026-09-30、Flagger 1.45.0、Traefik v3.7.13、項目5）。**Canary（weight）のみ対応**。A/B（`match.headers`）は黙って無視され全トラフィックがcanaryへ切り替わる。BlueGreen（`iterations`のみ）はcanaryに実ユーザーのトラフィックが流れないためTraefik組み込みメトリクスで分析できず、昇格もローリング更新になる。よって`rolloutStrategy.type`は`RollingUpdate | Canary`とする（`BlueGreen`は設計から外す）。Prometheusの`scrape_interval`が分析窓より長いと`no values found`で常に失敗する
- **メトリクスのラベル整合**: 実機で検証した（2026-09-30、項目7）。`addServicesLabels=true`で、Flagger組み込みクエリの期待する`<ns>-<target>-canary-<port>@kubernetescrd`と一致する。Traefikのメジャー/マイナーが変わったら再確認する
- **cluster-scopedなFlaggerの権限**: Flaggerは全テナントNamespaceのDeployment/Serviceを操作できる。Canary CRDは`ownerReferences`でOrchestratorのみが生成し、テナントにK8s APIを直接触らせない（既存の前提）ことで境界を保つ

## Related

- [ADR-0060](0060-plain-k8s-rollout-strategy-over-argo-rollouts.md): 本ADRによりsupersededされる（Argo Rollouts・Knative却下の判断は本ADRでも維持）
- [ADR-0002](0002-traefik-as-edge-gateway.md): Traefikの採用。本ADRはテナントIngressにも範囲を広げる
- [application-execution-design.md](../design/application-execution-design.md) 3.4・5・10章
- [observability-design.md](../design/observability-design.md)、[observability-implementation-todo.md](../todo/observability-implementation-todo.md) Phase 8: Prometheus
