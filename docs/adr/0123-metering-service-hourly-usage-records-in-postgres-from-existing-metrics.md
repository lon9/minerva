# ADR-0123: Metering Serviceを小さな別サービス（`metering-admin`）として作り、既存メトリクスから導いた1時間単位の使用量をPostgresに確定保存する

**Date**: 2026-10-22
**Status**: accepted（2026-10-22: Phase 0の実測を反映。[metering-service-spike-results.md](../spikes/metering-service-spike-results.md)）
**Deciders**: lon9, Claude

## Context

[ADR-0087](0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)は、Meteringサービスを作らず、利用量の元データの取得経路（Podのrequestsの時間積分、Build秒、レジストリ・ストレージの使用量ゲージ）だけを決めた。課金・プランはスコープ外で、テナント向けの使用量の参照API・画面も作らないとした。

2026-10-22、使用量をテナントに見せたいという要件が出た。これにより次の事情が変わる。

- 画面に出す数値は、Prometheusの保持期間（数日〜数週間）を超えて遡れなければならない。ADR-0087 Risksが「長期保存は未決定」と残していた論点が、いま決める必要のあるものになった
- 表示する数値は、あとから課金の根拠に使う可能性がある。取得失敗を0として埋めたり、閉じた期間の数値が後から変わったりしてはならない
- Prometheusだけでは、期間の確定・Organization単位の集計・欠測の明示ができない

一方で、省リソース方針（2026-09-09）と、ADR-0087が避けた「使用量イベントを集める重いサービス」は変わらない。Auditのホット層はClickHouse（[ADR-0044](0044-audit-log-storage-strategy.md)）だが、小規模構成でもKeeperが要り、Meteringのためだけに必須依存を広げたくない。

## Decision

1. **`metering-admin`を独立した小さなサービスとして作る**（`services/metering`、`cmd/metering-admin`、Platformに1組）。各サービスのホットパスには計測コードを入れない。使用量は**正本からpullで導く**。サービスが正本を持つメーター（レジストリ・ストレージ・Build・Databaseの容量）は、各サービスが公開する使用量RPC（`UsageSourceService`、trusted system serviceのみ許可）から取る。Kubernetesが正本のメーター（Podのrequests）は、ワークロードクラスタのPrometheusへの窓口である`workloadobs-admin`が、同じ`UsageSourceService`で返す（kube-state-metrics・recording rule・固定PromQL・クラスタへのfan-outは`workloadobs-admin`の実装の詳細）。**Meteringはどのクラスタのどのメトリクスも直接読まない**。メトリクス名・ラベルを暗黙の契約として共有しない（Prometheusを介した事実上のDB共有を避ける）
2. **1時間バケットの`usage_hourly`を、専用Postgres（`db/metering`）に確定保存する**。ClickHouse・時系列DBは使わない。古いデータは`usage_daily`へ日次ロールアップし、1時間粒度は既定13か月で破棄する
3. **collectorは`metering-admin`と同一プロセスの1 goroutine**とし、Postgresのadvisory lockでリーダーを1つに絞る。別プロセスを増やさない。毎時、直前の1時間を締めて書き込む
4. **書き込みは冪等**（`ON CONFLICT DO UPDATE`）。閉じた期間は、遅延許容窓（既定3時間）を過ぎたら不変にする。取得に失敗した区間は0で埋めず、`complete=false`の行として記録する
5. **単位は基本単位**（`core_seconds`、`byte_seconds`、`seconds`）で保存し、GB時間等への換算は表示側で行う。行は`meter`（資源）に加えて**`service`（どのサービスが使ったか: `application`・`function`・`job`・`database`・`build`・`registry`・`storage`）の次元を持つ**。`compute_*`の`service`はPodの`paas.dev/workload-kind`ラベルから取る。リソース単位（個々のApplication等）の内訳は持たない
6. **テナント向けの使用量参照APIを提供する**（`MeteringService.GetProjectUsage`）。ADR-0087 Decision 4の最後の項目「テナント向けの使用量の参照API・画面は作らない」を、本ADRで置き換える。Organization単位の集計とエクスポートは、Operator向けの`MeteringPlatformAdminService`に限る
7. **課金・プラン・単価・請求書・決済連携は本ADRの対象外**。境界は`usage_hourly`/`usage_daily`で、課金は別ADRでこのテーブルを読む
8. **クォータ制御は含めない**。強制は各サービス（`project_quotas`、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）が引き続き行う

9. **Phase 0の実測による確定事項**（詳細は[metering-service-spike-results.md](../spikes/metering-service-spike-results.md)）:
   - Podのrequestsの1時間の積分は`sum_over_time(<rule>[1h]) * 評価間隔`で計算する。`avg_over_time(...)*3600`は、Podが無い間に系列が消えるため過大になる（実測+64.7%）ので使わない
   - recording ruleの空の結果は「停止中の0」と「データ欠落」を区別できないので、心拍のruleでクラスタのカバーを判定し、カバーされていない期間は欠測として扱う
   - `compute_*`の`service`は`paas.dev/workload-kind`から取り、`function-schedule`は`function`に写像する。ビルドPod（`paas.dev/build-id`）は`compute_*`から除外する
   - kube-state-metricsは4系統のメトリクスに絞り、Prometheusは`kube_pod_status_phase`のRunning以外を捨てる（1Podあたりの系列は約28→約7）
   - snapshot型のソースは、重い計測を呼び出しの度に行わず、直近の計測結果と`measured_at`を返す
   - Prometheusの保持期間は`workloadobs-admin`が`/api/v1/status/flags`から読み、応答に載せる。最低3日を要件とする

メーターの定義、データモデル、API、障害時の扱いは[metering-service-design.md](../design/metering-service-design.md)に置く。

## Alternatives Considered

### Alternative 1: ADR-0087を維持し、Meteringサービスを作らない（Prometheusのみ）
- **Pros**: 追加のサービス・DBがない
- **Cons**: 表示できる期間がPrometheusの保持期間に縛られる。閉じた期間の確定、欠測の明示、Organization集計ができない。課金の根拠にできる品質のデータが残らない
- **Why not**: テナントへの使用量表示という新しい要件を満たせない

### Alternative 2: ClickHouse（Auditの基盤を共用）に保存する
- **Pros**: 件数が増えても余裕がある。Auditと運用知識を共有できる
- **Cons**: 概算で約7,000万行/年（1,000 Project×約8メーター）はPostgresで十分収まる。ReplacingMergeTreeは結果整合で、期間の確定・冪等upsertが課金用途に弱い。小規模構成でもKeeperを含むClickHouseが必須依存になる
- **Why not**: 件数に対して過剰で、帳簿に求める一貫性もPostgresのほうが素直に満たせる。行数が約10億を超えるなどの条件を満たしたら再検討する

### Alternative 3: 長期保存TSDB（VictoriaMetrics等）にメトリクスのまま保存する
- **Pros**: 既存のPromQLをそのまま使える
- **Cons**: 新しい常駐コンポーネントが増える。期間を閉じる・欠測を明示する・Organization単位で請求明細に落とすといった帳簿の操作ができない
- **Why not**: 省リソース方針に反し、帳簿の要件も満たさない

### Alternative 4: 各サービスが使用量イベントをMeteringへpushする
- **Pros**: サンプリングの粗さによる誤差がない
- **Cons**: 全サービスにホットパスの計測コードが入る。送信の欠落が課金の欠落になり、Auditと同様のingest経路と欠落の議論が必要になる。Podの資源秒はそもそもKubernetes側の事実で、サービスは知らない
- **Why not**: ADR-0087が避けた重い設計に戻る。導出できるものは導出する

### Alternative 5: すべてのメーターをPrometheus経由で取る（ADR-0087の経路のまま）
- **Pros**: 統合先が1つで、各サービスにRPCを足さずに済む
- **Cons**: ゲージ名・ラベルが暗黙の契約になる。公開側が改名してもコンパイルもテストも落ちず、Meteringが空を返す（課金元データでは過少計上になる）。サービスが正本を持つ値を、観測用基盤（best-effort、スクレイプ漏れ・カーディナリティ削減の影響を受ける）のコピー越しに読むことになる。PromQLでは認可の粒度を絞れない
- **Why not**: Prometheusを介した事実上のDB共有になる。サービス所有のデータは型付きの使用量RPCで取る。Podのrequestsも、Prometheusへの窓口である`workloadobs-admin`が同じ使用量RPCで返す（PromQLとクラスタ到達性を1か所に閉じ込め、Meteringは直接読まない）

### Alternative 6: 各サービス（`application-admin`・`function-admin`・`database-admin`）が自分のcomputeを報告する
- **Pros**: `service`の次元がサービスの自己申告で確定し、Podラベルに依存しない。サービス固有のメーターと同じ仕組みで揃う
- **Cons**: Podを持っているのは`orchestrator`で、admin系サービスはCRDを書くだけで実際のPodの数・時間を知らない（`orchestrator`はgRPCを公開していない）。CRDの状態からの計算（`replicas × requests`）では、ロールアウト中のsurge Pod、サイドカー、Knativeのスケール・トゥ・ゼロを取りこぼす。約10分のサンプリングでは短命なJob・Functionが欠け、取り戻せない。1クラスタ最大5万Pod（ADR-0097）を毎回listするとapiserverに重い。サービスごとに積分ロジックが増え、意味がずれていく
- **Why not**: 精度・規模・実装コストの点で、Podを正本とするPrometheus（`workloadobs-admin`が窓口）に劣る。サービス固有のメーター（Functionの呼び出し回数など）は、この案ではなく各サービスの`UsageSourceService`で後から追加できる

### Alternative 7: 既存サービス（`project-admin`等）に同居させる
- **Pros**: プロセスが増えない
- **Cons**: collectorの障害・負荷が無関係なサービスの可用性に影響する。責務が混ざり、権限（Prometheus読み取り、各クラスタへの到達）が広がる
- **Why not**: 障害の影響範囲と責務を分けたい。collectorは同居させるので、増えるプロセスは1つに留まる

## Consequences

### Positive
- Prometheusの保持期間に依存せず、テナントが過去の使用量を確認できる
- 課金の根拠に使えるデータ（冪等・期間確定・欠測の明示）が、課金を決める前に溜まり始める
- ホットパスを変えず、新しい常駐は`metering-admin`1つ。ストレージは既存パターンのPostgresで、ClickHouseへの依存を増やさない

### Negative
- 新しいサービスとDB（`db/metering`）の運用が増える
- 使用量RPCを、`registry-admin`・`storage-admin`・`build-admin`（または`build-controller`）・`database-admin`・`workloadobs-admin`（Podのrequests）に足す必要がある。ADR-0087が決めた「Project単位のゲージ/カウンタを公開する」は、このRPCに置き換わる（ゲージ・カウンタは作らない）
- 容量系はスナップショットなので、Meteringが一定間隔でサンプリングし、1時間の平均を取る（サンプル用の小さなテーブルが増える）
- ADR-0087の「Meteringサービスは作らない」という判断を一部覆す。理由は、課金用でなく表示と長期保存という要件の追加である
- 計測はサンプリング（requestsの時間積分、容量サンプルの平均）に基づき、実使用量ではなく**割り当て量**の積分である。実際のCPU・メモリ消費は反映しない

### Risks
- **Pod requestsの時間積分の元メトリクス**（kube-state-metrics、`paas.dev/project-id`のNamespaceラベルの公開）は、Phase 0で動作を確認した。追加コストはPod数に比例し、縮小後で、Prometheusが約32KB/Pod（約7系列）、kube-state-metricsが約12KB/Pod。ADR-0097の上限（1クラスタ5万Pod）に外挿するとPrometheusに約1.6GB、kube-state-metricsに約600MB。小さいクラスタでは無視できるが、大きいクラスタではkube-state-metricsのresourcesの調整かシャーディングが要る（外挿であり、5万Podでの実測ではない）
- **ワークロードクラスタのPrometheusまたは`workloadobs-admin`が一時的に落ちる/到達できない**と、その時間のCPU・メモリが取れない。保持期間（最低3日を要件とする）の範囲で後から再取得できるが、超えると`complete=false`で恒久的に欠測になる。RPCの区間型（Build）は正本から任意の期間を再取得できるが、スナップショット型（容量）は取れなかったサンプルを後から取り戻せない。欠測は課金額の過少計上になりうるため、課金に使う段階で扱い（按分・免除）を決める
- **スケールの前提は概算**（1,000 Project×約8メーター×24時間≈19万行/日）で、実測していない。行数が約10億を超える、または使用量グラフのp95が目標を超えたら、保存先（ClickHouse等）を再検討する
- Organization単位のテナント向け表示（Organization管理者が全Projectの合計を見る）は、Organization Adminが自前のメンバーテーブルで認可する（[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)相当）ため、`pkg/authz`の経路に乗らない。v1ではOperator向けに限る
