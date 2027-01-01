# ADR-0087: サプライチェーン（スキャン・SBOM・署名）と利用量の元データ（Meteringサービスは作らない）

**Date**: 2026-09-29
**Status**: accepted（2026-10-22: 「Meteringサービスは作らない」「テナント向けの使用量の参照API・画面は作らない」の2点は[ADR-0123](0123-metering-service-hourly-usage-records-in-postgres-from-existing-metrics.md)（accepted）が置き換える。Decision 4のPodのrequestsの時間積分は、`avg_over_time`ではなく`sum_over_time(...) * 評価間隔`で計算する（Podが無い間は系列が消えるため、`avg_over_time`は過大になる。Phase 0の実測: [metering-service-spike-results.md](../spikes/metering-service-spike-results.md)）。Decision 4の表のうち、Podのrequestsの時間積分は有効。Build秒・レジストリ・ストレージのメトリクス（ゲージ/カウンタ）の公開は、同ADRの使用量RPCに置き換わる）
**Deciders**: lon9, Claude

## Context

未決事項14番として、イメージのスキャン・署名・SBOMと、利用量のメータリングが残っていた。既存の設計は次のとおりだった。

- 脆弱性スキャン連携は、Registryの設計で「スコープ外（YAGNI）」（[container-registry-design.md](../design/container-registry-design.md) 1章）。署名・SBOMは、どの文書にも記述がない
- Metering/Billing Serviceは、各設計書で一貫してスコープ外で、全体構成図に未実装のノードがあるだけである。Registryとストレージは「使用量の集計のみ」としている
- 停止中のApplicationは資源を使わない（[ADR-0086](0086-explicit-application-suspend-resume-instead-of-auto-scale-to-zero.md)）ため、利用量の元データが稼働の実態を反映している必要がある
- `Build.spec.source.type=image`（`existingImage`）は、外部のイメージを指定できる（[application-execution-design.md](../design/application-execution-design.md) 3.3章）。レジストリの外にあるイメージは、レジストリ側の対策の対象にならない

省リソース方針（使用リソース最小化を前提にコスパを最大化する）に沿い、新しい常駐サービスは増やさず、既存の仕組みから導く。課金・プランは引き続きスコープ外である。

## Decision

### 1. 脆弱性スキャン: zotの組み込み機能（情報のみ、ゲートなし）

- zotのCVEスキャン拡張（Trivyのデータベースを使う）を有効にし、レジストリ上のイメージの脆弱性情報をzot自身が持つ。Build Podにはスキャンを載せない
- 結果は情報提供のみとする。重大な脆弱性があっても、Releaseの作成やデプロイを拒否しない（ゲートしない）
- Application/Build/ReleaseのRPCやstatusには、v1では脆弱性の件数を写像しない。参照はzotのAPI（`registry-admin`経由）に限る。写像の要否は、利用の実態を見て別途判断する
- `existingImage`（外部イメージ）はレジストリに入らないためスキャンされない。この扱いは本ADRで変えない（Risks参照）
- 設定と、スキャン用データベースの更新（定期ダウンロード）・ディスク使用量は、実装時にzotの公式ドキュメントで確認する

### 2. SBOM: Buildpacksの標準出力をそのまま残す

- BuildpacksがイメージにSBOMを含める標準の機能を有効のままにする。集約・検索・APIは作らない
- Kanikoで作るイメージにはSBOMを付けない

### 3. 署名: v1では見送る

イメージのpushはtoken認証（[ADR-0073](0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)）によりプラットフォームのBuildに限られ、署名の検証点（admissionのポリシー）を足すと構成要素が増える。検証点を足す動機は、外部イメージの信頼性であり、外部イメージの扱いの方針が決まった時点で別ADRで検討する。

### 4. 利用量の元データ: 新サービスなしで既存の仕組みから導く

Metering/Billing Serviceは作らない。課金・プランもスコープ外のままとし、将来の課金に備えて、元データの取得経路だけを定める。

| 利用量 | 取得元 |
|---|---|
| PodのCPU・メモリの資源秒（Application・worker・Job共通） | K8sのPodのrequestsを、既存のPrometheusで時間積分する（stateメトリクスの提供元は実装時に確認）。停止中のApplicationはPodがないため自然に0になる |
| Buildの実行秒 | `build-controller`が、Buildの完了時に`paas_build_seconds_total{project_id}`を加算する |
| レジストリの容量 | `registry-admin`が、Project単位の使用量ゲージを公開する（Registry設計の「使用量の集計」を具体化） |
| ストレージの容量 | `storage-admin`が、Project単位の使用量ゲージを公開する |

- Project単位への集約は、`env-*`のNamespaceに`paas.dev/project-id`ラベルを付け（`EnvironmentReconciler`）、Prometheusのrecording ruleでNamespaceのメトリクスにProjectを結び付ける。Podに個別のラベルは付けない
- `project_id`をラベルにするメトリクスは、上記のBuild・レジストリ・ストレージの少数に限る。Podごとのメトリクスにプロジェクトのラベルを増やしてカーディナリティを増やすことはしない
- 外向きの通信量（egress）と、ログの量は、v1では計測しない
- テナント向けの使用量の参照API・画面は作らない

## Alternatives Considered

### Alternative 1: スキャン・署名・SBOMをすべて見送る（YAGNI）
- **Pros**: 追加の設定がない
- **Cons**: 脆弱性に気付く手段が全くない。zotの組み込み機能で追加のサービスなしに得られる情報を捨てることになる
- **Why not**: 追加コストが小さく、情報提供だけなら運用への影響が少ない

### Alternative 2: スキャンでデプロイをゲートする
- **Pros**: 脆弱なイメージの本番反映を防げる
- **Cons**: 判定基準・例外承認・スキャン待ちの遅延など、ポリシー設計が必要になる。偽陽性でデプロイが止まる運用負荷がある
- **Why not**: 情報提供の運用実績がない段階で導入するのは早い

### Alternative 3: 専用のMetering Serviceを設計する
- **Pros**: 使用量イベントの集計・保存・照会APIを一元化できる
- **Cons**: 独立サービス・データストア・集計ジョブが増え、課金が要らない間は無駄になる
- **Why not**: 省リソース方針に反する。既存のPrometheusとCRD statusからの導出で足りる

### Alternative 4: 利用量を何も決めない
- **Pros**: 決定が不要
- **Cons**: 後から課金や割当の議論が出た時、元データの経路がなく、過去の分が取れない
- **Why not**: 取得経路（ラベルとゲージ）は、いま決めておけば追加コストがほぼない

## Consequences

### Positive
- 新しい常駐サービスを増やさずに、脆弱性情報とSBOMが得られる
- 停止中のApplicationやJobを含め、資源の実使用に沿った利用量の元データが取れる
- カーディナリティを増やさず、Project単位の集計ができる

### Negative
- スキャンは情報提供のみで、脆弱なイメージのデプロイを止められない
- Kanikoのイメージは、SBOMがない
- Prometheusの保持期間を超える長期の利用量は残らない

### Risks
- 外部イメージ（`existingImage`）は、スキャンもSBOMも署名検証も対象外で、プラットフォームが内容を保証できない。外部イメージの許可範囲は[ADR-0088](0088-external-image-allowlist-with-digest-pinning.md)で、運用者が設定する許可リスト（既定は自レジストリのみ）とダイジェスト固定に決めた。許可したレジストリのイメージの安全性は引き続き保証されない
- Prometheusの保持期間を超えた利用量の長期保存は未決定で、課金を実装するときに決める必要がある
- zotのCVEスキャン拡張は実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目10、zot v2.1.21）。機能は成立する（GraphQLで件数・一覧が取れ、DBは起動時に自動取得）が、**追加でメモリ約570MB（なしの約83MBに対し約650MB）とディスク約2.9GB**を使い、DBは外部（ghcr.io）から取得する。省リソース方針に照らして重いため、**既定は無効（opt-in）**とし、運用者がHelm値で有効化する（有効化時はメモリ1GB以上・ディスク4GB以上を見込む）。**2026-09-30に決定（lon9）: 既定は無効、有効化は運用者のHelm値**
- Podのrequestsを時間積分するメトリクスの提供元（kube-state-metrics等）を新たに導入する必要がある場合、省リソース方針に対する追加コストになる
