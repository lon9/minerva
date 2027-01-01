# ADR-0097: 実行基盤の規模はワークロードクラスタを複数持つ（マルチクラスタ）ことで賄う

**Date**: 2026-10-05
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0003](./0003-crd-based-state-management.md)はApplication実行基盤の状態をCRDとしてK8sのetcdに置くと決めた。Phase 0の負荷計測（`e2e/devcluster/etcd_capacity_test.go`）では、1Application（Build/Release/ConfigRevisionの履歴を保持上限いっぱいまで含む）が約79KBで、etcd推奨上限の8GiBに収まるのは約76,000 Application（Deployment/Service/HPA等の実行基盤オブジェクト分を見込むと1〜2割減）だった。

audit-logの規模目標（10万Project）を実行基盤にも当てはめると、1Project 1Applicationでも約8GBで推奨上限を超える。etcdの容量以外にも、1クラスタのPod数・watch/listの負荷といったK8s自体の上限がある。したがって1つのクラスタで10万Projectを受け持つ前提は成り立たず、実行基盤側の規模の賄い方を決める必要があった。

## Decision

実行基盤のワークロードクラスタ（CRDとワークロードを載せるK8sクラスタ）を複数持ち、規模はクラスタを増やして賄う。CRDをetcd以外のストアへ移すことはしない（ADR-0003は維持する）。

1クラスタあたりの収容数は**50,000 Application**を目標とし、これに達したクラスタには新規配置せず次のクラスタに回す。設計上の天井は約60,000とする。

- 根拠: 実測79KB/Application＋実行基盤オブジェクト分1〜2割で約91KB。etcd推奨上限8GiBの70%（アラート閾値）は約64,000 Applicationで、天井を約60,000とした。50,000ならetcd使用率は約57%で、アラートまでに余裕がある
- etcd以外の上限（HA 2レプリカで約10万Pod、K8sの実用上限は約15万Pod。informerは約3KB/オブジェクトで、50,000 Applicationのとき約4GB/controllerレプリカ）が先に効く可能性が高いため、天井まで詰めない
- 履歴の保持（Release/Build各3件なら約33KB/Application）を絞れば同じ容量で収容数を増やせる。引き上げは実測で確認してから行う
- 必要なクラスタ数は「Project数×1Projectあたりの平均Application数÷50,000」。ほぼすべてのProjectがワークロードを持ち、マイクロサービス構成で1Projectに複数のApplicationを置く想定なので、10万Project×平均5個なら約50万Applicationで約10クラスタになる。当初の「2〜3個」は1Project 1Applicationの仮定だったため撤回する。この規模ではクラスタごとの基盤の運用コストが効くため、1Applicationあたりのetcd使用量（履歴保持の絞り込み）を先に詰める価値が高い

**配置の単位はProject**とする。1つのProjectのEnvironment・Applicationはすべて同じクラスタに置く。Projectはすでにテナント・認可・クォータの境界で、Project内の通信・Workload IdentityのBinding・レジストリの認可・サービス依存グラフがクラスタを跨がずに済む。Applicationの単位だとBuild/Release/Config/Bindingが複数クラスタに散らばる。Environment単位は将来の拡張として残す。1つのProjectが偏る問題は、ProjectあたりのApplication数のクォータで抑える（上限値は別途決める）。

Projectの配置先は、Project Serviceの`Project`に`cluster_id`として持たせる。作成時に決め、以後は変えない。クラスタの一覧（ID・接続先・状態）もProject Serviceに置き、新しいサービスは作らない。割り当てはCreateProject時のfill-firstとし、現在のクラスタが目標（50,000 Application）に達するまで埋めてから次のクラスタに回す（クラスタ数を最小にする）。容量は、実際のApplication数ではなく、Projectが確保したクォータの合計（単位）で数える（Project ServiceはApplication数を知らないため）。クォータの持ち方・確保・強制は「クォータと容量」に定める。クラスタの追加は当面、設定による手作業とし、Cluster APIは使わない（クラスタ自体の作成・運用のためのもので、Projectの配置先決定には合わない）。

サービスの置き方は種類で分ける。controller（orchestrator・build-controller）は各ワークロードクラスタの中に置く（自クラスタのapiserverをwatchするだけで、クラスタ間のwatch通信とinformerキャッシュが自クラスタ分で済み、障害もクラスタ内に閉じる）。gRPCのadmin系（application-admin・build-admin・release-admin）はPlatformクラスタに1組だけ置き、リクエストごとにProjectの`cluster_id`からクラスタを引いて、クラスタごとのK8sクライアントでCRDを読み書きする。admin系はinformerを持たず（`pkg/kubeclient`の直接クライアント）、全クラスタ分のCRDがPlatformのメモリに載ることはない。クラスタごとのクライアントの解決（現在の`kubeclient.New()`の置き換え）と、クラスタごとのServiceAccount資格情報は実装時に行う。クラスタごとのクライアントは初回に1度だけ作り、作り直さない。そのため`PLATFORM_KUBE_CLUSTERS`が指すkubeconfigは、資格情報を埋め込みではなく`tokenFile`（projected ServiceAccount token等）で参照する。client-goはtokenFileを更新に追従して再読込するが、埋め込みのトークンやクライアント証明書はプロセス再起動まで固定される（証明書ファイルの再読込はclient-goのkubeconfig経路では行われないため、証明書に頼らない）。dev（kind等の証明書埋め込みkubeconfig）は再起動前提で許容する。

クラスタを跨ぐ経路のうち、次を決める。
- テナントのアプリへの通信: 各ワークロードクラスタにTraefikとFlaggerを置く。DNSはクラスタごとのワイルドカードで、Projectの`cluster_id`に対応するクラスタのLBに向ける。ホスト名は`<slug>-<hash>.<cluster>.apps.<domain>`とし、証明書もクラスタごとに発行する（[ADR-0080](./0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)「6. マルチクラスタでの名前空間」。PSLの登録の要否は、同ADRの6の2026-12-01の決定に従う）。Routing Serviceは未着手で、そこで扱う
- コンテナレジストリ（zot）: Platformに1つだけ置く。ワークロードクラスタからはクラスタごとのpull資格情報で取得し、ビルドは各クラスタのbuild-controllerが行って中央レジストリにpushする。帯域が問題になったら、各クラスタにpull-throughキャッシュを足す（作り方は[ADR-0151](./0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)で決め、実装した）
- SPIFFE/SPIREは導入しない。ワークロードの身元は現在のWorkload Identity（projected ServiceAccountトークンをIAMが検証する、ADR-0063/0067）の延長で足りる。通信は「各クラスタのcontroller→Platform（ハブ）」でJWT認証で済み、クラスタ同士が直接相互mTLSで話す要件はない。SPIREはサーバー・ノードエージェント・登録エントリの運用が増え、省リソース優先に合わない。Pod同士のクラスタ間相互mTLSの要件が出たら、先にCiliumのClusterMeshやmutual authを検討する

- Workload Identity: 各クラスタのOIDC発行元（issuer）とJWKSのURLをクラスタ一覧（Project Service）に持たせ、IAMはトークンの`iss`から対応するJWKSを引いて検証する。JWKSは各クラスタの公開OIDC discovery（認証不要）から取る（現在のIAMはapiserverのJWKSを自身のServiceAccountトークンで取るため、他クラスタには認証できない）。Hydraのトークンフックにはissuerが渡らず、同じsubject（例: `system:serviceaccount:orchestrator:orchestrator`）が複数クラスタでBindingされると曖昧として拒否される。orchestratorやbuild-controllerは各クラスタに同じ名前で置くため必ず衝突する。そこで、フックはHydraが送る`request.payload.assertion`（提示されたアサーション）の`iss`を読み、`(issuer, subject)`でBindingを引く。`iss`を検証しなくてよいのは、Hydraがアサーションの署名を、そのissuer・subjectで登録したtrust grantの鍵で検証済みの場合にだけフックを呼ぶため（実Hydraで`payload.assertion`が届くこと、同一subjectが2つのissuerで別々のServiceAccountに解決されることを`e2e/workload_identity_jwt_bearer_test.go`で確認済み）。当初案はexchange時にissuerをトークンのextに積むものだったが、IAMから追加で送る情報が要らないこちらに改めた
- ワークロードクラスタからPlatformへの送信（audit・通知・Storage・Registry Admin等）: Platformに、ワークロードクラスタ向けの外部公開エントリポイントを新設する。ADR-0096のinternal entryPoint（ループバック/VPN限定）や`*.svc.cluster.local`の名前はワークロードクラスタから届かない。認証はクラスタごとに別のHydra clientを発行し、クライアントIDから送信元クラスタを識別する。controllerの接続先は現在もアドレスの環境変数で受けているため、設定の変更で足りる

Platformクラスタは小さなK8s（k3s等）で運用する。Docker（Compose等）での運用は、Helm・Traefik・iam-nodeagentなどのデプロイ定義がK8s前提で、別形式を保守するコストがかかるため採らない。最小構成（小規模・開発）では、Platformとワークロードクラスタを1つのクラスタで兼用してよく、その場合はクラスタ一覧に自分自身を1件だけ登録する。開発はこれまでどおりProcfileで動かす。

「Projectからクラスタを引く処理」は1か所の関数にまとめ、各サービスはそれを経由する。Application/Environment単位の配置の要件（リージョン・GPU・prod/stagingの隔離など）は、出るとしても多くはEnvironment単位で、そのとき関数の中身を差し替えれば対応できる（未リリースで後方互換が要らないため、先回りはしない）。
- **この数字は暫定で、実測で見直す**。`etcd_capacity_test.go`を20,000件程度まで増やし、informerのメモリ・大量list時のレイテンシ・etcdのdbSizeの伸びを測る（複数ノードetcdのレプリケーション負荷と書き込みレートの上限も未計測）

## Alternatives Considered

### Alternative 1: 1クラスタのまま、CRD保持量を絞る・etcdを調整する
- **Pros**: 構成が単純
- **Cons**: 履歴を絞っても1Applicationは約33KBで、10万Projectは約3.3GB＋実行基盤オブジェクトとなり、etcd以外の上限（Pod数・watch）が残る。quota引き上げはdefrag・スナップショット・リストアを重くする
- **Why not**: 上限を先送りするだけで、10万Projectの規模に対する答えにならない

### Alternative 2: ApplicationをAggregated APIやPostgresに置く
- **Pros**: etcd容量の制約から外れる
- **Cons**: ADR-0003の覆しになり、controller-runtimeのinformer・reconcileの利点を失う。実装コストが最大
- **Why not**: 実需が出るまで見送る。省リソース優先の方針にも合わない

## Consequences

### Positive
- ADR-0003の前提（CRD＋etcd）を保ったまま、クラスタを足せば収容数が増える
- 障害・アップグレードの影響範囲をクラスタ単位に閉じられる

### Negative
- 「どのProject/Environment/Applicationがどのクラスタにあるか」の配置情報とその管理が新たに必要になる
- Orchestrator・build-controller・release-adminなどCRDを読み書きするサービスが、クラスタを跨いで動く設計に変わる
- クラスタごとの基盤（Flagger、Traefik、BuildKit、zot等）の運用コストが増える

### Risks
- 配置の単位を誤ると、後から再配置（クラスタ間移動）が必要になり高くつく。単位はProjectに決め、Environment単位の要件が出たときは「Projectからクラスタを引く関数」の差し替えで対応する

## クォータと容量

（2026-10-06追記。当初の「Projectのクォータ（Application数）の合計で容量を数え、作成時に固定値を割り当てる」を改める）

クォータはProjectが持つ。ただし`projects.application_quota`のようなApplication専用の列にはせず、種別非依存にする。クラスタの容量を決めるのはApplicationの個数ではなくetcdのバイト数とPod数で、FaaS（Function CRD、ADR-0064）が加わるとCRDの大きさも数も異なるため。

- **持ち方**: `project_quotas(project_id, kind, reserved)`。`kind`は今は`application`のみ。FaaSを足すときは種別を増やすだけで、スキーマとクラスタ容量式を変えずに済む
- **クラスタ容量は「単位」で数える**: `clusters.application_capacity`を`capacity_units`に改める。Applicationを1単位とし、目標は50,000単位。Functionなど他の種別の重みは、その設計時に実測して決める（今は決めない）。クラスタの使用量は`reserved × 種別の重み`のProject合計
- **Functionの重み（[ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)、FaaSスパイクS4・S9）**: etcdの観点では1 Function約94KBで、Application（約91KB）とほぼ同じなので**重みは1単位**とする。ただしFunctionは、Knativeのcontroller・autoscaler・activatorのメモリ（3,000件でcontroller 531Mi・autoscaler 372Mi）と、Traefikの`IngressRoute`数（Functionごとに2本）にも比例する。そのためクラスタあたりのFunction数には、単位とは別に**暫定上限3,000**を置く（32GB級ホストでの10,000件の実測で見直す）。超える分はワークロードクラスタを増やして吸収する
- **確保は必要になった分だけ（予約方式）**: CreateProjectで大きな固定値を確保しない。サービス（Application Service、将来はFunction Service）が、リソース作成時に`ReserveQuota(project_id, kind, delta)`をProject Serviceへ要求する。クォータ枠が空いていればそのまま使い、足りなければProject Serviceが所属クラスタの空きを見て拡張する。空きが無ければ`ResourceExhausted`（クラスタ満杯）。作成失敗・削除時は`delta`を負にして返す。同時要求で多少超過しうるが、ロックはしない（既存のCreateと同じ方針）
- **強制は各サービス**: 現状`application_quota`は列と容量計算にあるだけで、CreateApplicationは何も強制していない。Application Serviceが`CreateApplication`で確保を要求し、Project Serviceが応答する。Project ServiceはApplication数を知らなくても、確保量というProject自身のデータだけで容量を管理できる（前提は崩れない）
- **満杯対策は運用**: Projectのクラスタ間移動を許さない（後述）ため、満杯に近づく前にクラスタを足す。`capacity_units`を目標の80%（50,000なら40,000）に設定して、既存Projectが拡張する余地を残し、新規Projectの配置だけを先に止める。実際の安全網は、etcd使用率70%のアラート（クラスタ内のApplication数ではなくetcdの実使用量を監視する）
- **Organization単位のクォータ**（Project数の上限・合計の上限）はここでは扱わない。Organization Serviceの領域で、クラスタ配置とは目的が異なる

## Projectのクラスタ間移動

当面は許さない。必要ならProjectを作り直す。移動にはCRD・PVCの中身・レジストリのイメージ参照・Workload IdentityのBinding（発行元が変わる）・DNSの切り替えなど多くの移し替えが要り、要件が見えない段階で設計コストをかけない。fill-firstと50,000のクォータ管理で、クラスタが埋まって移したくなる状況はほぼ避けられる。未リリースなので、必要になったときに`cluster_id`を不変とする制約を外して設計する。

## 実装時の変更点

- Project Service: `Project`に`cluster_id`、クラスタ一覧（ID・接続先・issuer・JWKS URL・状態・容量）、CreateProjectでのfill-first割り当て、`project_quotas`と`ReserveQuota`（「クォータと容量」）、CreateApplicationでのクォータ強制
- 「Projectからクラスタを引く関数」と、`kubeclient.New()`のクラスタごとのクライアント解決への置き換え（admin系3サービス）
- controller（orchestrator・build-controller）のワークロードクラスタ向けHelm展開、クラスタごとのServiceAccount・Hydra client
- IAM: 複数issuer対応の`ExchangeWorkloadIdentityToken`（`iss`からJWKSを引く）、Hydraのトークンフックでの`(issuer, subject)`解決
- Platformのワークロードクラスタ向け公開エントリポイント
- 各ワークロードクラスタのTraefik・Flagger、クラスタごとのワイルドカードDNS、レジストリのpull資格情報
- 20,000件程度までの負荷計測による50,000の見直し

## 更新（2026-11-20、DES-02・DES-13。DOC-03）

アーキテクチャレビュー（CF-06、CF-18、CF-20）を受け、「障害の影響範囲をクラスタ単位に閉じる」の**閉じている範囲と閉じていない範囲**を次のとおり正確にする。

- **資格情報の影響範囲: クラスタ単位に閉じた。** 呼び出し元クラスタの識別は、レジストリで `service_name` から引く（命名規約 `<service>-<clusterID>`。`pkg/caller` の `RequireClusterOf`）。クラスタ別のServiceAccountは別々の `service_name` を持ち、あるクラスタの資格情報では他クラスタ名義の呼び出しは通らない。`ServiceGroup` はクラスタ間で共有するため、識別の鍵にしない。クラスタ間で共有する設計のもの（システムバケットの名前空間はgroup単位、[ADR-0092](0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)）は照合しない。
- **Platform障害の波及: 閉じていない。** ワークロードクラスタはIAM・Hydra・レジストリ・Storageなど、Platform側に依存する。Platformが止まったときにワークロード側へ許す劣化の範囲は未決（DES-07）。決まるまで、本ADRの「障害・アップグレードの影響範囲をクラスタ単位に閉じられる」はワークロードクラスタ内の障害にのみ当てはまる。
- **クラスタ喪失時の復旧:** 「Projectは移動しない」を維持する。復旧は同じクラスタをetcdスナップショット（[ADR-0137](0137-per-store-rpo-rto-and-backup-destinations.md)）から戻す方法に限り、別クラスタへの移設・Databaseの台帳の退避は設計しない（[ADR-0140](0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md)）。
- **収容数の見直し:** 負荷計測（TST-09）は未了で、1クラスタの収容数（DES-06）は未決。計測の後にここへ追記する。
- **pull-throughキャッシュ（2026-12-24追記）:** [ADR-0151](./0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)（2026-12-06）で実装済み。3ノード以上で使ったときの帯域の実測はOPS-08に残る。

## 更新（2026-11-28、クラスタの自動スケールと作成）

[ADR-0146](0146-cluster-capacity-two-lines-standby-clusters-and-node-autoscaling.md)と[ADR-0147](0147-create-and-join-workload-clusters-from-the-operator-side-cli.md)は、本ADRの次の点を置き換える。どちらもaccepted（2026-11-28）で、実装は[実装TODO](../todo/cluster-autoscaling-implementation-todo.md)の順に進める。実装するまでは、現在のコードは本ADRの方式で動く。

- **容量の線:** `capacity_units`を目標の80%にして既存Projectの拡張余地を残す（「クォータと容量」）という方式は、実装では実現していない。新規配置と予約の拡張が同じ`capacity_units`で止まるためである。ADR-0146は線を2本に分ける。
- **クラスタの登録と追加:** 「設定で登録し、追加は手作業」は、状態の正をDBに置いて`STANDBY`を追加し（ADR-0146）、接続を運用者の側のコマンドで行う方式（ADR-0147）にする。
- **Cluster API:** 本ADRで見送ったのは、Projectの配置先を決める手段としてである。クラスタを作る手段としての比較はADR-0147にある。

