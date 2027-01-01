# アプリケーション実行基盤 実機スパイク計画

[application-execution-design.md](../design/application-execution-design.md)の実装Phaseに入る前に、実クラスタで確認する項目の計画。設計の各ADRが「実装前に実機で確認する」としたリスクを1か所に集め、検証手順・成功条件・失敗時の影響を定める。**実施はDockerが使える環境で行う**（WSL2ではDockerが断続的に使えなくなる、AGENTS.md参照。使えない間は実施せず、結果を推測で埋めない）。

結果は各項目の「結果」欄に、実施日・使ったバージョン・観測した事実を記入し、失敗時の影響に書いた文書へ反映する。

## 実施順序

項目1（検証クラスタの構築）が他のすべての前提になる。項目2〜4はクラスタの基盤（runsc・Cilium）の確認で、他の項目より先に行う。項目5〜9はFlagger/Traefik関連で、この順に依存する。項目10〜13は独立しており、並行してよい。

| # | 項目 | 依存 | 失敗時に影響する文書 |
|---|---|---|---|
| 1 | 検証クラスタ（kind + Cilium + runsc）の構築 | なし | ADR-0089 |
| 2 | gVisor下でのPod実行（exec probe、Kaniko、Buildpacks） | 1 | ADR-0070, ADR-0085 |
| 3 | CiliumでのNetworkPolicy強制（ipBlock、既定全拒否） | 1 | ADR-0081 |
| 4 | gVisorとCiliumの組み合わせ | 1 | ADR-0081 |
| 5 | FlaggerのTraefik providerの対応範囲 | 1 | ADR-0071 |
| 6 | `skipAnalysis`とDeployment更新の順序（Rollback） | 5 | ADR-0071 |
| 7 | Traefikのメトリクスラベルと`workload_id`の対応 | 5 | ADR-0071, ADR-0079 |
| 8 | TLSStore既定証明書とTraefikServiceの組み合わせ | 5 | ADR-0080 |
| 9 | Flaggerのprimary Deploymentを0にしたときの挙動（停止・再開） | 5 | ADR-0086 |
| 10 | zotのCVEスキャン拡張（設定・DB更新・リソース消費） | 1 | ADR-0087 |
| 11 | ビルドコンテナに資格情報を渡さずにできるキャッシュの読み書き | 1, 2 | ADR-0084 |
| 12 | Buildpacksの標準SBOM出力、Build時のダイジェスト解決の到達性 | 2 | ADR-0087, ADR-0088 |
| 13 | CronJobの`startingDeadlineSeconds`・時計ずれ | 1 | ADR-0085 |
| 14 | rootless BuildKitのlocalキャッシュ（import/export、restore/save） | 1, 2 | ADR-0084, ADR-0091 |
| 15 | ログ収集エージェント（Fluent Bit / OTel Collector）の比較と、ログ量の暴走対策の初期値 | — | ADR-0079 |
| 16 | テナント向けPubSubの公開経路（Traefik `IngressRouteTCP`のSNI、接続元IP、Accountのスケール） | — | ADR-0046, ADR-0045 |

## 1. 検証クラスタの構築

- **問い**: kind上にCilium（kube-proxyなし、または本番と同じ構成）とrunsc（RuntimeClass `gvisor`）を導入できるか。WSL2のカーネルで動くか
- **手順**: `disableDefaultCNI: true`のkind設定でクラスタを作り、Ciliumを入れる。kindノードのコンテナにrunscとcontainerdのハンドラを導入し、`RuntimeClass gvisor`を登録する。`runtimeClassName: gvisor`のPodが起動することを確認する
- **成功条件**: `runtimeClassName: gvisor`のPodがRunningになり、Pod内の`dmesg`または`uname -a`がgVisorのカーネルを示す。Ciliumのstatusが正常
- **失敗時の影響**: ADR-0089 Decision 4に従い、条件付きのopt-inスイッチを別ADRで検討する。以降の項目2〜4は、ステージング相当のクラスタで実施する
- **結果**: **成功**（2026-09-30、WSL2 + Docker Desktop）。バージョン: kind v0.33.0（K8s v1.37.0、containerd 2.3.4）、Cilium 1.20.2、gVisor release-20260921.0。手順は[scripts/spike/setup-cluster.sh](../../scripts/spike/setup-cluster.sh)に再現可能な形で置いた
  - `runtimeClassName: gvisor`のPodがRunningになり、`uname -a`が`4.19.0-gvisor`、`dmesg`が`Starting gVisor...`を示した（通常のPodはホストのWSL2カーネル`6.18.33.2-microsoft-standard-WSL2`）。`cilium-dbg status`は正常
  - **→ ADR-0089 Decision 4の条件付きopt-inスイッチは不要**（WSL2でrunscが動く）
  - 実施上の注意（環境依存、設計への影響なし）: (a) gVisorは単体バイナリ配布（`.../latest/<arch>/runsc`）が廃止され、`gvisor-bin/`を伴う`gvisor.tar.bz2`（sha512あり）の配布になっている。`runsc`・`containerd-shim-runsc-v1`と`gvisor-bin/`を同じディレクトリに置く。(b) kindノードのcontainerd設定は`version = 2`なので、ハンドラのキーは`io.containerd.grpc.v1.cri`（`io.containerd.cri.v1.runtime`ではない）

## 2. gVisor下でのPod実行

- **問い**: (a) exec probeが動くか（ADR-0085）、(b) Kanikoが`--force`付きで動くか、(c) Buildpacksが`BP_DISABLE_PTY=true`で動くか（ADR-0070）、(d) PSS `restricted`の非rootのPodが動くか
- **手順**: 小さなDockerfile・アプリで、KanikoとBuildpacksのBuild Podをgvisorで実行する。exec probe付きのworker相当のDeploymentを実行する
- **成功条件**: Buildが成功しイメージがpushされる。exec probeでreadinessが成立する
- **失敗時の影響**: exec probeが不可ならADR-0085のProbe `exec`を外し、workerはPod Runningのみとする。Build系はADR-0070のワークアラウンドを見直す
- **結果**: **成功。ただしADR-0070のワークアラウンドは今回のバージョンでは再現しなかった**（2026-09-30、gVisor release-20260921.0、K8s v1.37.0、Cilium 1.20.2）。in-clusterの`registry:2`（平文HTTP）をpush先にした
  - (a)(d) **exec probe・PSS `restricted`**: `pod-security.kubernetes.io/enforce=restricted`のNamespaceで、`runtimeClassName: gvisor`＋非root（65532）＋`readOnlyRootFilesystem`＋`drop: [ALL]`＋`seccompProfile: RuntimeDefault`のDeploymentが起動し、exec形式のreadiness/livenessが成立した。probe対象のファイルを消すとreadinessが`0/1`に落ち、失敗側も正しく検出された
  - (b) **Kaniko**（`gcr.io/kaniko-project/executor:v1.23.2-debug`、gvisor下）: `--force`付きでBuild・pushが成功。**`--force`なしでも成功した**（このバージョンとgVisorの組み合わせではランタイムの自動検出が失敗しなかった）。ADR-0070が引くkaniko#789は再現しないが、`--force`は無害なので付与を続けてよい。Kanikoはアーカイブ済みのため（ADR-0070 Risks）、代替の検討は別課題のまま
  - (c) **Buildpacks**（`paketobuildpacks/builder-jammy-base`のlifecycle `creator`をgvisor下で実行）: Go・Node.js（npm）の両アプリで、**`BP_DISABLE_PTY=true`でも`false`でもBuild・pushが成功**した（Goは両条件でイメージのダイジェストが同一）。ADR-0070が挙げるPTYの`permission denied`（libpak#468、gvisor#14761）はこの環境では再現しなかった。ワークアラウンドは無害なので付与を続けるが、**「必須」という記述は緩めてよい**（gVisorのバージョンが上がった結果か、libpakのサブプロセスがPTYを要求する経路をこれらのアプリが通らなかっただけかは切り分けていない）
  - **発見（Build Podの設計への影響あり）**: `creator`を`runAsUser: 1000`で起動すると`failed to exec as user 1001:1000: operation not permitted`で失敗する。paketoのbuilderのCNBユーザーはuid **1001**/gid 1000で、lifecycleは自分のuidがそれと違うとユーザー切り替えを試みて権限不足になる。Buildpacksの実行Podは`runAsUser: 1001, runAsGroup: 1000, fsGroup: 1000`にする（ADR-0070の「uid 1000固定」の記述はuid 1001、gid 1000に直す）。rootは不要で、Build Podも非rootで動く
  - 副産物（項目12(a)の一部）: 上のBuildpacksのexporterのログに`Adding layer 'buildpacksio/lifecycle:launch.sbom'`が出ており、SBOMレイヤーがイメージに含まれる。中身の形式（SPDX/CycloneDX/Syft）の確認は項目12で行う
  - 未検証: Dockerfileの`RUN`にデバイス・特権を要する命令がある場合、Buildpacksのビルダー（`jammy-full`等）や他言語、大きなイメージでの性能、`BP_DISABLE_PTY`が必要になる経路の特定

## 3. CiliumでのNetworkPolicy強制

- **問い**: ADR-0081の標準NetworkPolicy（`default-deny`、Traefikからのingress、DNS、インターネット許可＋プライベート範囲・メタデータ・ノードの除外）が、Ciliumで意図通りに強制されるか。特に`ipBlock`の`except`の挙動
- **手順**: 別のEnvironmentのNamespaceへの通信、メタデータのアドレス、ノードのアドレス、クラスタ外へのHTTPSを、テスト用Podから試行する
- **成功条件**: 許可した通信のみ成功し、Environment・Projectを跨ぐ通信、プライベート範囲、メタデータ、ノードへの通信が拒否される
- **失敗時の影響**: `ipBlock`が期待通りに動かない場合、ADR-0081のegress設計を見直す（Cilium固有ポリシーの採用可否を判断）
- **結果**: **成功**（2026-09-30、Cilium 1.20.2、K8s v1.37.0）。検査は[scripts/spike/netpol-check.sh](../../scripts/spike/netpol-check.sh)（ADR-0081 3章のポリシーを再現し、適用前後で同じプローブを打つ）。13プローブすべてで、適用前は到達でき、適用後は期待通りになった
  - 到達できた（OPEN）: 同一NamespaceのPod、Traefikの公開entryPoint、DNS（kube-dns）、インターネット（1.1.1.1:443）
  - 遮断された（BLOCKED）: 別EnvironmentのPod（Pod IP・Service DNS名の両方）、Traefikのinternal entryPoint、K8s API（Service IP・コントロールプレーンノードの6443）、kubelet（ノードの10250）、ノード上のhostNetworkのリスナー、メタデータのアドレス`169.254.169.254`（workerノードの`lo`に付与したリスナーで、適用前は到達できることを確認した上で遮断を確認）、クラスタ外のプライベート範囲のIP（kindのDockerネットワーク上の別コンテナ）
  - **ADR-0081の懸念（`ipBlock`がクラスタ内部のエンドポイントに効かない）は問題なし**: `0.0.0.0/0` + `except`（プライベート・リンクローカル・共有アドレス・Pod/Service/ノードのCIDR）で、Cilium上でも別EnvironmentのPod・ノード・K8s APIへは到達できない。Cilium固有ポリシーは不要
  - 未検証: IPv6（kindをIPv4のみで構成）、`allow-egress-storage`（SeaweedFSはこのクラスタに未導入。同一Namespace外へのSelectorベースの許可は`allow-ingress-from-traefik`・`allow-egress-minerva-gateway`と同じ形で成立している）、クラウドのメタデータの実体（ローカルのリスナーで代用）

## 4. gVisorとCiliumの組み合わせ

- **問い**: gVisorのPodでも、Ciliumのポリシーとサービスの通信（Service経由、DNS）が正しく動くか
- **手順**: 項目3のテストを、gvisorのPodで繰り返す。Service・DNSの解決とPod間通信を確認する
- **成功条件**: 項目3と同じ結果になる
- **失敗時の影響**: ADR-0081の「実行PodもgVisor必須」とNetworkPolicyの両立を見直す
- **結果**: **成功（ただしCiliumの設定変更が必須）**（2026-09-30、Cilium 1.20.2、gVisor release-20260921.0）。`RUNTIME_CLASS=gvisor`で項目3と同じ検査を実行し、13プローブすべてが項目3と同じ結果になった
  - **発見（設計への影響あり）**: Ciliumを`kubeProxyReplacement=true`の既定（`Socket LB Coverage: Full`）で入れると、**gVisorのPodはポリシーを適用する前から、ClusterIP（Service・kube-dns・K8s APIのService IP）に到達できない**（Pod IPへの直接接続は通る。通常のPodは同条件で通る）。`cilium-dbg monitor`では、SYNの宛先がClusterIPのまま`-> stack`でホストへ渡されており、BPFがDNATしていなかった。原因は、gVisorが独自のnetstackでPodのnetns内のソケットフック（socket-LB）が効かず、Pod側のtcのLBも行われないため
  - **対処**: `socketLB.hostNamespaceOnly=true`（Podのトラフィックをtcレベルのサービス変換に戻す）。`Socket LB Coverage: Hostns-only`になり、gVisorのPodからもClusterIP・DNSが解決できることを確認し、その状態で上記13プローブが通った
  - **反映が必要**: 本番のCilium Helm values、開発クラスタ（ADR-0089、[scripts/spike/setup-cluster.sh](../../scripts/spike/setup-cluster.sh)には反映済み）。ADR-0081のRisksに追記した。`kube-proxy`を使う構成なら発生しない可能性があるが、本番はCilium前提（ADR-0078〜0088の決定）のため、この設定を必須の前提として扱う
  - 未検証: Hubble・FQDNなどCilium固有機能とgVisorの組み合わせ（採用していないため対象外）、`hostNamespaceOnly`にした場合のServiceの性能差（負荷は本項目の対象外）

## 5. FlaggerのTraefik providerの対応範囲

- **問い**: Flagger（`provider: traefik`）が、canary（重み付け）・BlueGreen・A/Bのうち、どの戦略に対応しているか。ADR-0071のRollingUpdate/BlueGreen/Canaryへの写像が成立するか
- **手順**: FlaggerとTraefik（`TraefikService`の重み付け）を導入し、各戦略のCanaryを作成して動作を確認する。公式ドキュメントの記述と実際の挙動を照合する
- **成功条件**: Canaryの重み付けが段階的に進み、分析の成否で昇格・ロールバックされる。BlueGreenの可否が確定する
- **失敗時の影響**: 非対応の戦略は、`Release.spec.rolloutStrategy.type`から外す（設計書3.4章・5章、ADR-0071）
- **結果**: **Canary（weight）のみ対応。A/Bは非対応、BlueGreenはTraefik組み込みメトリクスでは成立しない**（2026-09-30、Flagger 1.45.0、Traefik v3.7.13、K8s v1.37.0、Prometheus（prometheus-community/prometheus、スクレイプ5秒））。`kind`上の`spike5`で検証
  - **Canary（`stepWeight`/`maxWeight`）**: `TraefikService`（`traefik.io/v1alpha1`、Traefik v3のCRDグループでFlaggerは動作した）に`weighted.services: [<name>-primary, <name>-canary]`が作られ、25→50→昇格→完了まで進んだ。分析失敗（メトリクス取得不可）が`threshold`に達すると、weightが`primary=100`に戻りロールバックされた。昇格後の`TraefikService`は`primary=100`のみ
  - **A/B（`iterations` + `match.headers`）は非対応**: FlaggerのTraefik router（`pkg/router/traefik.go`）はweightしか扱わず`match`を無視する。実際に`TraefikService`が`primary=空, canary=100`になり、**ヘッダーに関係なく全トラフィックがcanaryへ切り替わった**（エラーにならず黙って全量切替になる）。テナントに露出してはならない
  - **BlueGreen（`iterations`のみ、`stepWeight`なし）**: 分析中`TraefikService`は`primary=100`のままで、canaryに実ユーザーのトラフィックが流れない。Flagger組み込みのTraefikメトリクス（canaryのservice系列）が生成されず`no values found`となり、iterationが進まず`threshold`到達でロールバックした（`webhook`でcanary Serviceへ直接負荷を掛け、別の指標で判定する構成が別途必要）。昇格は「canaryのspecをprimaryへコピー」でローリング更新になり、**トラフィックの瞬時切替ではない**
  - **反映**: ADR-0071の「BlueGreen」写像は成立しない。設計書3.4・5章の`rolloutStrategy.type: BlueGreen`は削除する（`RollingUpdate | Canary`の2種）。A/Bは設計に無いので影響なし。ADR-0071 Alternative 2の「BlueGreenで高速Rollback」の代替は元々本ADRで廃止済み
  - **副産物（分析メトリクスの前提）**: (1) 組み込みクエリは`traefik_service_request_duration_seconds_bucket{service=~"<ns>-<target>-canary-...@kubernetescrd", code, le="+Inf"}`を使う（`addServicesLabels=true`が必須）。(2) **Prometheusの`scrape_interval`が`analysis.metrics[].interval`より長い、または設定不正でリロード失敗**（`scrape_timeout > scrape_interval`が一例）だと`rate()`が値を返さず常に`no values found`になる。スクレイプ間隔は分析窓の1/3以下を目安にする。(3) canaryが受ける流量が少ないと最初の数回は`no values found`になるので、`threshold`は3では不足しうる（本検証は10で通した）
  - 未検証: Flagger 1.45.0以外のバージョン、`mirror`（HPA連携`autoscalerRef`は2026-10-02に実クラスタ検証済み。application-execution-implementation-todo.mdの該当項目を参照）

## 6. `skipAnalysis`とDeployment更新の順序（Rollback）

- **問い**: Rollback（旧Releaseのpod templateの書き戻し）で、`Canary.spec.skipAnalysis`の切り替えとDeployment更新のどちらを先にすると、分析を飛ばして昇格できるか
- **手順**: 進行中でない状態で、`skipAnalysis: true`→Deployment更新、Deployment更新→`skipAnalysis: true`の両順序を試し、Flaggerの挙動を観測する
- **成功条件**: 安全に分析を飛ばして旧Releaseへ戻る順序が確定する
- **失敗時の影響**: 設計書5章のRollback手順を、確認した順序で更新する。両順序で不安定ならRollbackの実装方式（Canaryの削除・再作成等）を再検討する
- **結果**: **順序は問わず、いずれも分析を飛ばして約10秒で昇格した**（2026-09-30、Flagger 1.45.0）。3パターン: (A) `skipAnalysis: true`→Deployment更新、(B1) Deployment更新→約1秒後に`skipAnalysis: true`（Flaggerの次tick前）、(B2) Deployment更新→約17秒後に`skipAnalysis: true`（分析が始まりweight=25の後）。いずれも`Promotion completed! Canary analysis was skipped`となり、(B2)は**進行中のcanary分析を中断してその場で昇格**した（weight 25のまま`primary`へspecがコピーされる）
  - 制約: (1) `skipAnalysis`は**Canaryが`Succeeded`に戻っても`true`のまま残り、次のreleaseも無検証で昇格する**。Rollback完了後に必ず`false`へ戻す。(2) 適用は次のreconcile tick（`analysis.interval`）で行われるため、`skipAnalysis`の反映は最大1 intervalかかる。(3) (B2)の通り、`skipAnalysis: true`は進行中の別の（悪い）rolloutも検証なしで昇格させる。Rollbackは「進行中rolloutが無い状態」で行い、進行中なら先に止める
  - **反映**: 設計書5章のRollback手順を「(1) `skipAnalysis: true`をpatch、(2) Deployment（pod template）を旧Releaseへ書き戻す、(3) `Succeeded`を確認して`skipAnalysis: false`へ戻す」に更新する（順序は(1)先を推奨。(1)を先にすると分析が始まる余地が無い）

## 7. Traefikのメトリクスラベルと`workload_id`の対応

- **問い**: TraefikのPrometheusメトリクスのラベル（service・router名）から、`workload_id`（Application ID）を、Flaggerの`MetricTemplate`とworkloadobsの固定PromQLで一貫して導けるか
- **手順**: `IngressRoute`・`TraefikService`の命名を設計書の通りに生成し、Traefikのメトリクスに現れるラベル値を確認する
- **成功条件**: ラベル値から`workload_id`を機械的に導ける。導けない場合は、命名規則を確定する
- **失敗時の影響**: ADR-0071とworkload-observability-design.mdのPromQL・命名を、確認した規則に合わせる
- **結果**: **`workload_id`を機械的に導ける。ただしアプリ全体の指標は`service`ではなく`router`系列の`service`ラベルを使う**（2026-09-30、Traefik v3.7.13、`addServicesLabels`・`addRoutersLabels`・`addEntryPointsLabels`有効）。実際の命名（Namespace `env-<uuid>`、アプリ`app-0123456789ab`）で計測した
  - `traefik_service_*`（`_requests_total`、`_request_duration_seconds_*`）の`service`ラベル: `<ns>-<app>-primary-<port>@kubernetescrd`と`<ns>-<app>-canary-<port>@kubernetescrd`（Namespace名が`env-`+UUID36字で計40字、ラベル全体で100字超でも**切り詰め・ハッシュ化なし**）。canaryの系列は、canaryがweightを持つ間だけ出る
  - `traefik_router_*`の`service`ラベル: `<ns>-<app>@kubernetescrd`（`TraefikService`=Flaggerの頂点。primaryとcanaryの合算）。`router`ラベルは`<ns>-<ingressroute名>-<rule hash20桁>@kubernetescrd`で、**ruleのhashを含むためworkloadobsの照合キーに使わない**
  - **確定する規則**: (a) Flaggerの組み込みクエリは`<ns>-<target>-canary-...`で照合され、`target`=Deploymentの名前=`<application-id>`と一致するので、追加のMetricTemplateなしで動く。(b) workloadobsの固定PromQLは、`ERROR_RATE`/`LATENCY`を**`traefik_router_requests_total`・`traefik_router_request_duration_seconds_*`の`service="<ns>-<application-id>@kubernetescrd"`**で取る（canary中も連続した系列になる）。`<ns>`と`<application-id>`を両方サーバー側で埋め込むため、ラベルからの逆算は不要（逆算は、`<ns>`が`env-`+UUID36字の固定長であれば可能だが、Application IDの形式が未決のため前提にしない）。(c) IngressRouteの名前は`<application-id>`のままで、`TraefikService`名と一致させる（Flaggerは`TraefikService`をCanary名で作る）
  - **副次的な確認**: Service名が数字始まりでも、K8s v1.37.0では作成できた（`--dry-run=server`でも受理）。設計書3.0節の「DNS-1035必須、英小文字始まり」は保守的な前提で、v1.37のAPIサーバーでは緩和されている。ただし他のK8sバージョン（本番はDO/GKE）では未確認なので、`application-id`を英小文字始まりで払い出す方針は変えない
  - **反映**: workload-observability-design.mdの`PromQL`章にルータ系列の使用を追記し、ADR-0079のPromQLのラベル規則を確定させる。ADR-0071 Risksの「メトリクスのラベル整合」は解消

## 8. TLSStore既定証明書とTraefikServiceの組み合わせ

- **問い**: ワイルドカード証明書を`TLSStore`の既定証明書とし、`IngressRoute`を`tls: {}`のみにした構成で、Flaggerが管理する`TraefikService`経由でもTLSが正しく終端されるか（ADR-0080）
- **手順**: cert-managerのワイルドカード証明書（テスト用の発行元でよい）を`TLSStore`に設定し、canary中の`IngressRoute`にHTTPSで接続する
- **成功条件**: canary中も、`<slug>-<hash>.<apps-domain>`で証明書エラーなく接続できる
- **失敗時の影響**: ADR-0080の`IngressRoute`のTLS設定を見直す
- **結果**: **成功**（2026-09-30、Traefik v3.7.13、Flagger 1.45.0）。テスト用のCA（openssl）で`*.apps.spike.local`のワイルドカード証明書を作り、Secret（`kubernetes.io/tls`）を`traefik` Namespaceに置き、`TLSStore`（名前は`default`固定）の`defaultCertificate.secretName`に指定した。**cert-managerからの発行は未検証**（Secretを直接作成。TLSStore側の挙動の検証が目的）
  - `IngressRoute`は`entryPoints: [websecure]`、`tls: {}`のみ（`secretName`なし）で、`services: [{name: app1, kind: TraefikService}]`（Flaggerが管理する頂点）を参照した。アイドル時・canary（weight 0→25→50→Promoting）の全期間、`--cacert`付きのHTTPS接続が`200`、証明書検証`0`（OK）を返した。同一hostにprimary/canaryの両バージョンが返り（25%時に8回中2回、50%時に4/4）、TraefikServiceの重み付けと終端TLSが両立した
  - 未知のSNIでも既定証明書（`CN=*.apps.spike.local`）が返る（TLSStoreの既定が効いている）
  - 未検証: 専用entryPoint `apps`（本検証は`websecure`）、cert-managerのワイルドカード（DNS-01）、証明書更新時の挙動

## 9. Flaggerのprimary Deploymentを0にしたときの挙動

- **問い**: 停止（`suspended: true`）でDeploymentを0レプリカにしたとき、Flaggerが`<application-id>-primary`を元の数へ戻すか。Canary CRDを削除・再作成する方式が必要か、`revertOnDeletion`の挙動はどうか（ADR-0086）
- **手順**: 稼働中のCanary管理下のApplicationについて、(a) Deploymentのレプリカを0にする、(b) Canary CRDを削除して0にする、の両方を試し、再開時の挙動も確認する
- **成功条件**: 停止中にレプリカが0のまま保たれ、再開で元のReleaseが復帰する方式が確定する
- **失敗時の影響**: ADR-0086の停止の実装方式（Canaryの削除・再作成）を、確認した方式で更新する。安定しない場合は、停止・再開の対象をFlagger管理外に限る等を再検討する
- **結果**: **Canaryの削除・再作成方式は不可。`Canary.spec.suspend: true` + primaryのスケールが最も安全**（2026-09-30、Flagger 1.45.0）。HPA（`autoscalerRef`）付きの停止/再開は実クラスタ検証済み
  - **(a) primaryを0にする**: `app1-primary`を`kubectl scale --replicas=0`すると、Flaggerは60秒以上戻さず0のまま維持した（アイドル中はprimaryのレプリカ数を調整しない）。元Deployment（`app1`、Flaggerが0にしている）を2にしても放置され、Flaggerは0に戻さない（**こちらを触るとトラフィックを受けないPodが余計に走る**）
  - **(a-1) 停止中にpod templateを更新する**: primaryが0のときにpod templateを変えると、Flaggerは元Deploymentを1にスケールアップし、**`TraefikService`にprimary=75/canary=25を設定した。primaryに0 Podなので25%でなく75%が到達不能になる**。canaryにも実ユーザーの流量が無いため分析は進まず、`threshold`到達で失敗した。停止中にReleaseを更新できる設計だと、実際にこの状態が起きる
  - **(a-2) `Canary.spec.suspend: true`**: Flaggerが`skipping canary run as object is suspended`とログを出し、suspend中のpod template変更を一切処理しない。`suspend: false`にした時点で「新revision」として通常のCanaryロールアウトが始まる（停止中の変更は再開時に反映される）
  - **(b) Canaryを削除する**（`revertOnDeletion`未指定）: primary Deployment・`<app>`/`<app>-primary`/`<app>-canary`のService・`TraefikService`が**`ownerReferences`でCanaryにぶら下がっており、Canary削除でGCされる**。元Deployment（`app1`）は0のまま残り、IngressRouteの参照先（TraefikService）も消えるため、停止ではなく実質的な削除になる
  - **(c) Canaryを再作成する**: ターゲットが0レプリカでも`app1-primary`は**1レプリカ**で作られ、元のレプリカ数（例: 2）には戻らない（primaryの数はターゲットの`spec.replicas`から決まり、0だと1になる）。再作成後にターゲットを2にしても、Flaggerはprimaryを2にせず（primary=1のまま）、元Deploymentも0に戻さない
  - **結論と反映**: ADR-0086の停止・再開は「Canary削除・再作成」を採らず、次の方式にする。停止＝(1) `Canary.spec.suspend: true`、(2) primary Deploymentを`replicas: 0`にする、(3) 元Deploymentは0のままにする。再開＝(1) primaryを元のレプリカ数へ戻す、(2) Podが揃ってから`suspend: false`。`web`のService/IngressRoute/TraefikServiceは残るので、停止中のリクエストは503（Podが無い）になる（ADR-0086の記述どおり）。**`suspend`前にpod template変更を防ぐため、停止中もReleaseの更新は`suspended: false`に戻るまでCanaryに反映されない**（受け入れるか、UpdateReleaseを拒否するかは設計判断）
  - （HPA付きCanaryでprimaryを0にしたときの挙動は2026-09-30の実クラスタ検証でprimary 0↔2の往復を確認済み。当時の懸念: HPAは`replicas=0`のときautoscalingを止める仕様だがFlaggerのprimary HPAとの組み合わせは未確認）、`revertOnDeletion: true`の挙動

## 10. zotのCVEスキャン拡張

- **問い**: zotのCVEスキャン拡張の設定方法、データベースの更新頻度とサイズ、メモリ・CPU・ディスクの消費（ADR-0087）
- **手順**: zotの公式ドキュメントを確認して拡張を有効にし、イメージをpushして結果を取得する。DB更新の時間帯とネットワーク使用量、Podのリソース使用量を観測する
- **成功条件**: 追加のリソース消費が省リソース方針の許容範囲（許容値は結果を見て運用者が判断）に収まり、結果をAPIで取得できる
- **失敗時の影響**: 消費が過大なら、スキャンの見送りをADR-0087で決める
- **結果**: **機能は成功。ただし追加のリソース消費は大きく、省リソース方針に対して有効化の是非を運用者が判断する必要がある**（2026-09-30、zot v2.1.21（`ghcr.io/project-zot/zot-linux-amd64:latest`、Trivy v0.74.0内蔵）、K8s v1.37.0、単一レプリカ、`emptyDir`）
  - **設定**: 設定ファイルの`extensions.search.enable: true`と`extensions.search.cve.updateInterval`（今回は`24h`）のみ。別のスキャナやサイドカーは不要（zot本体がTrivyを内蔵し、DBを`storage.rootDirectory/_trivy`に置く）。CVE拡張は`search`拡張の一部
  - **DBの取得と更新**: 起動直後に自動で`ghcr.io/aquasecurity/trivy-db:2`と`trivy-java-db:1`をダウンロードした（trivy-db 約15秒、Java DB 約82秒、合計約97秒で完了）。以後は`updateInterval`ごとに更新を試みる（ログ: `cve-db update completed, next update scheduled after interval`）。**zotが外部（ghcr.io）へ到達できる必要がある**（エアギャップ環境ではDBのミラーが要る）
  - **結果の取得**: GraphQL（`POST /v2/_zot/ext/search`）の`CVEListForImage(image:"<repo>:<tag>")`で、`Summary{Count MaxSeverity CriticalCount HighCount MediumCount LowCount UnknownCount}`とCVE一覧が取れた。`podinfo:6.7.0`は128件（Critical 3）、`node:24-slim`は116件（Critical 4）、`ubuntu:22.04`は23件（Medium最大）。スキャンは初回の問い合わせ時にオンデマンドで実行され、DBの準備後は2秒以内に結果が返った。EOLディストリのイメージには`vulnerability detection may be insufficient`の警告がログに出る
  - **リソース消費（同じ4イメージを保存した状態での比較）**: メモリ（working set）は **CVE拡張あり 約650〜684MB / なし（`search`のみ） 約83MB**で、追加は**約570MB**（アイドル60秒後も下がらない。DBをメモリマップするため）。ディスクは`_trivy`が**約2.9GB**（`db/trivy.db` 1.4GB + `java-db/trivy-java.db` 1.5GB）。CPUはアイドル時ほぼ0、DB更新時と初回スキャン時に短時間上がる。**レプリカごとにDBを持つ**ので、レプリカを増やすと比例して増える
  - **Kanikoイメージ・Buildpacksイメージともに対象**（レジストリに入った全イメージが対象で、SBOMの有無に依存しない）
  - **判断材料（運用者向け）**: ADR-0087は「消費が過大なら見送りも選択肢」とした。追加約570MBのメモリ・約2.9GBのディスクは、zot本体（約83MB）の約7倍で、省リソース方針（[ADR-0087](../adr/0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)、project_minerva_tech_selection_criteria）に照らして重い。**既定は無効（opt-in）とし、有効化を運用者のHelm値で選べるようにする**のが妥当。有効化時のリソース要求（メモリ1GB以上、PVC 4GB以上）を文書化する。**2026-09-30決定（lon9）: 既定は無効（opt-in）**
  - 未検証: DB更新の実測ネットワーク量（ダウンロード進捗はJava DBの圧縮済み約118MiBを確認、trivy-dbの圧縮サイズは未取得）、`updateInterval`を短くした場合の負荷、`emptyDir`でなくPVC（本番）での挙動、Trivyの`javaDBRepository`/`dbRepository`を社内ミラーへ向ける設定、複数レプリカでの共有

## 11. 資格情報を渡さないキャッシュの読み書き

- **問い**: ADR-0069のpushコンテナ分離を保ったまま、Buildpacksのcache imageとKanikoの`--cache-repo`の読み書きができるか（ADR-0084）
- **手順**: ビルドコンテナにはレジストリ資格情報を渡さず、キャッシュの参照先だけを指定してBuildを実行する。キャッシュの書き込みがpushコンテナ側で行えるか確認する
- **成功条件**: 2回目のビルドでキャッシュが使われ、ビルドコンテナがレジストリの資格情報を持たない
- **失敗時の影響**: ADR-0084 Risksに従い、キャッシュ専用の読み取り専用トークンを検討する。それも不可なら、キャッシュを見送る
- **結果**: **Buildpacksは成立する（ローカルの`-cache-dir`＋init/最終コンテナで永続化）。Kanikoのレイヤーキャッシュは資格情報なしでは成立せず、キャッシュ専用スコープの資格情報を渡すとテナントのコードから読める**（2026-09-30、lifecycle（paketobuildpacks/builder-jammy-base）、Kaniko v1.23.2、zot v2.1.21、gVisor release-20260921.0、Cilium 1.20.2）。書き込みは認証必須・読み取りは匿名可のzotで検証した（レジストリ設定の差以外に、匿名で書けるレジストリだと「資格情報なし」を検証できないため）
  - **前提の発見（zotの設定）**: zotは既定ではDockerスキーマ2のmanifestを`MANIFEST_INVALID`で拒否する。Kaniko（既定でDocker形式）のpush、および`alpine:3.16`のようなDocker形式イメージのコピーがすべて失敗した。**`http.compat: ["docker2s2"]`を設定すると通る**。レジストリ（zot）のHelm values・設計に必須の設定として入れる（項目2でKanikoが通ったのは、push先が`registry:2`だったため）
  - **資格情報なしでのレジストリキャッシュは開始時に失敗する**: Kaniko（`--cache-repo`）は「push permission check」で`POST .../blobs/uploads/`が401になり即座にエラー終了。Buildpacks（`-cache-image`）も`validating registry write access ... POST`で失敗する（キャッシュ書き込みが検査される）。「読み取りだけ匿名、書けないなら劣化して動く」とはならない
  - **キャッシュ専用スコープの資格情報を渡すと動く**: zotのアクセス制御（リポジトリパターン別）で、`cachew`ユーザーに`app-cache/**`のみ`read/create/update`を許可し、`apps/**`へは書けない（`403`）ことを確認した。Kanikoは1回目で`Pushing layer ... to cache`、2回目で`Using caching version of cmd`（再利用）。Buildpacksも`CNB_REGISTRY_AUTH`で2回目に`Restoring data ... from cache`（1回目30秒、2回目19秒）
  - **ただし資格情報はビルドコンテナ内のテナントのコードから読める**: (1) Buildpacks: npmの`postinstall`から`env | grep CNB_REGISTRY_AUTH`が1件ヒットした。(2) Kaniko: Dockerfileの`RUN`から`/kaniko/.docker/config.json`が読めた（Kanikoは`/kaniko`を保持したままルートFSに展開する）。よって「資格情報を持たない」原則（ADR-0069）とレジストリキャッシュ（書き込み）は両立しない。スコープを絞る場合は、Application単位のキャッシュ用リポジトリ（`app-cache/<application_id>`）と、そのリポジトリ専用の資格情報が必要（テナント間のキャッシュ汚染を避けるため）。zotの静的な設定ではApplication単位のユーザーは現実的でなく、APIキー/OIDC等の動的な仕組みが要る
  - **ADR-0084の「固定タグ`buildcache`、Applicationにつき1つ、上書き」はKanikoに当てはまらない**: Kanikoはレイヤーのハッシュ（例: `553a16e6...`）をタグにして`RUN`ごとに別のタグで保存するため、上書きされず増える（TTLは読み取り側の`--cache-ttl`のみで、レジストリの掃除は別途要る）。Buildpacksの`-cache-image`は1タグ
  - **資格情報を渡さない方式（Buildpacksのみ、検証済み）**: Pod内で(1)init `restore`（匿名read、`crane export <cache-repo>:cache - | tar -x -C /cache`）、(2)init `creator`（`-cache-dir=/cache`、資格情報なし）、(3)最終コンテナ `save`（push用の資格情報を持つ、`tar -C /cache -cf ... && crane append -t <cache-repo>:cache`）の順に実行する。`creator`の時点で資格情報はPodに無い（`save`のSecretは最終コンテナだけにマウント）。ADR-0069のpushコンテナ分離と同じ形で、固定タグ`cache`を上書きでき、2回目のビルドで`Restoring data ... from cache`（キャッシュ約200MB、Node.jsアプリ。1回目31秒→2回目24秒）。**キャッシュは差分でなく毎回全体をtarで上げ下げする**（アプリによってはサイズが大きくなる）
  - **反映（ADR-0084 Decision 4）**: (1) Buildpacksは上記のinit/最終コンテナ方式を採用し、ビルドコンテナに資格情報を渡さない。(2) **Kanikoのレイヤーキャッシュは見送る**（資格情報なしでは成立せず、渡すとテナントに露出するため）。Kanikoの高速化が必要なら、別ADRでApplication単位のキャッシュ用資格情報の払い出しを検討する。(3) キャッシュの保存先は他のイメージと別のリポジトリ（`app-cache/<application_id>`）とする。(4) 復元時のtar展開は`--no-same-owner`と絶対パス・`..`の拒否で行う（テナントのコードが作ったtarを、次のビルドが展開するため）
  - 未検証: PSS `restricted`＋NetworkPolicy下での`save`/`restore`（本検証はNetworkPolicyなし）、キャッシュが数GBになるアプリでの転送時間、`-layout`（OCI layout）モード（ADR-0069の「pushコンテナ」がイメージ自体をどう渡すかの詳細は本検証の対象外。イメージのpush先は`registry:2`で代用した）、`crane`イメージの採用可否（供給元・サイズ）

## 12. Buildpacks SBOMとダイジェスト解決の到達性

- **問い**: (a) BuildpacksがイメージにSBOMを含めるか（ADR-0087）、(b) `build-controller`のダイジェスト解決のステップが、許可された外部レジストリへ到達できるか（BuildのPodのNetworkPolicyとの関係、ADR-0088）
- **手順**: (a) ビルドしたイメージのSBOMレイヤーを確認する。(b) ダイジェスト解決のステップを、NetworkPolicyを適用したPodで実行する
- **成功条件**: SBOMが含まれる。許可リストのレジストリへ到達でき、許可外へは到達できない
- **失敗時の影響**: SBOMは有効化の設定を見直す。到達できない場合は、ダイジェスト解決の実行主体・NetworkPolicyの許可範囲をADR-0088・ADR-0081で見直す
- **結果**: **(a)(b)とも成功。ただし(b)の「許可外へは到達できない」はNetworkPolicyでは実現できない**（2026-09-30、Buildpacks lifecycle（paketobuildpacks/builder-jammy-base）、Cilium 1.20.2、gVisor release-20260921.0）。再現は[scripts/spike/digest-resolve-check.sh](../../scripts/spike/digest-resolve-check.sh)
  - **(a) SBOM**: 項目2でビルドした Node.js（npm）アプリのイメージ（12レイヤー）のレイヤー7に `/layers/sbom/launch/<buildpack>/<layer>/sbom.{cdx,spdx,syft}.json`が入っていた。**CycloneDX 1.3・SPDX 2.2・Syft JSONの3形式**が、Buildpack（lifecycleのlauncher、ca-certificates、node-engine、npm-install）ごとに出る（`npm-install`にはアプリの依存`left-pad@1.3.0`が載り、`node-engine`は`Node Engine@24.21.0`）。ほか、旧形式の`sbom.legacy.json`もある。**追加設定なしで含まれる**（BuildpacksのSBOM出力は既定で有効）。SBOMは`launch`用のみ確認（`build`用は最終イメージに含まれない）。Kanikoは含めない（ADR-0087の決定どおり）
  - **(b) ダイジェスト解決の到達性**: ADR-0081の既定ポリシー（`default-deny` + `allow-egress-dns` + `allow-egress-internet`）を適用したNamespaceのgVisor Podから、`curl`で匿名トークン→`HEAD /v2/<repo>/manifests/<tag>`の`Docker-Content-Digest`を取得できた: ghcr.io（`stefanprodan/podinfo:6.7.1`）とdocker.io（`library/busybox:1.36`）のどちらも成功。**許可リストに無いレジストリ（quay.io）にも同じPodから到達できた（HTTP 401＝到達済み）**。標準のNetworkPolicyはホスト名で制限できず、`ipBlock`だけなので、レジストリの許可リストは**ネットワーク層では強制できない**
  - **自レジストリ（クラスタ内）**: 既定のポリシーでは、クラスタ内のレジストリ（プライベート範囲）は**到達できない**（`allow-egress-internet`が`10.0.0.0/8`等を除外するため）。解決を行うPodには、自レジストリのPod/Serviceへの`allow-egress-own-registry`（レジストリのラベル＋ポートを指定）を**別途足す**必要がある。足すと、ダイジェストを解決できた
  - **反映**: (1) ADR-0088の許可リストは`CreateBuild`のバリデーションと、ダイジェスト解決を行うコードのホスト検査（許可リスト外のホストへは接続しない、リダイレクト先も検査）で強制する。NetworkPolicyには頼らない。(2) ダイジェスト解決を行うPodのNetworkPolicyは、既定の`allow-egress-internet`に加え、`allow-egress-own-registry`（自レジストリのPod・ポート）が必要。ADR-0081のポリシー表に追加する。(3) 解決をPod内で行うと、テナントの指定したホストに到達しうるため、ホストは許可リストの固定値だけを使いテナント入力を接続先にしない（SSRF対策）
  - 未検証: 認証が必要なレジストリ（対象外）、レートリミット（docker.ioの匿名pullは制限がある）、IPv6

## 13. CronJobの`startingDeadlineSeconds`・時計ずれ

- **問い**: 時計ずれやコントローラーの停止後に、CronJobが実行を取りこぼす・重複させる挙動を、`concurrencyPolicy`と`startingDeadlineSeconds`でどこまで制御できるか（ADR-0085）
- **手順**: 短い間隔のCronJobで、コントローラーの停止・再開、ノードの時計ずれを模擬し、実行の欠落・重複を観測する
- **成功条件**: `Forbid`と`startingDeadlineSeconds`の設定で、重複が起きず、許容範囲の取りこぼしに収まる設定値が決まる
- **失敗時の影響**: ADR-0085のJobの既定値・保証（at-most-once等）の記述を更新する
- **結果**: **`Forbid`＋`startingDeadlineSeconds`で重複は起きず、コントローラー停止後の取りこぼしは「最新の1回だけ、期限内なら実行」になる。時計ずれは未検証**（2026-09-30、K8s v1.37.0、kind）。毎分のCronJob4本（`Forbid`で期限30秒／600秒、実行が100秒に及ぶ`Forbid`／`Allow`）を用い、kube-controller-managerの静的Podのmanifestを退避して約200秒停止（09:51:52〜09:55:12）し、復帰後を観測した
  - **重複**: どのCronJobでも、同じスケジュール時刻のJobが2つできることはなかった。`Allow`は前回のJobが実行中でも次が起動した（`overlap-allow`は重なった）。`Forbid`は実行中なら起動を見送る
  - **停止中の取りこぼし**: 停止中の4スケジュール（09:52〜09:55）は、復帰後に**まとめて実行されず、最新の未実行1回だけ**が扱われる。期限600秒の`long-deadline`は復帰直後（09:55:33、スケジュールの33秒後）に1回実行された。期限30秒の`short-deadline`は33秒経過していたためその回は**スキップ**され、次の定時（09:56:00）から再開した
  - **`Forbid`の遅延実行**: `overlap-forbid`（実行100秒、期限200秒）は、実行中に見送られた09:51:00の回が、前のJobの終了直後（09:51:49）に**遅れて実行された**。`Forbid`は「見送り」ではなく、期限内なら「前の完了後に遅らせて実行」する。期限を長くすると、長時間ジョブでは実行が詰まり続ける（間隔より実行が長いと常に遅れる）
  - **反映（ADR-0085）**: 既定は`concurrencyPolicy: Forbid`、`startingDeadlineSeconds`は**必須で有限値**にする（未指定だと停止が長い間の未実行が無期限に「期限内」になり、復帰時に古い回が実行される）。値は、コントローラー復帰にかかる時間（今回は約20秒）を上回り、かつ「遅れて実行しても害がない」最大時間とする。目安は間隔の1/2〜1倍（毎分なら30〜60秒）。保証は**at-most-once寄り（最大1回/スケジュール）**で、取りこぼしは許容する。**exactly-onceは保証されない**（K8s公式にも重複の可能性がある）ため、冪等でない処理はJob側で冪等化する
  - 未検証: ノードの時計ずれ（kindはホストと同じ時計を共有し、模擬できない）、複数のコントローラー間のリーダー交代中の重複（単一コントロールプレーン）、タイムゾーン（`timeZone`）

## 14. rootless BuildKitのlocalキャッシュ

- **問い**: ADR-0084のBuildKit版キャッシュ（Addendum 2026-10-03）が成立するか。ビルドコンテナに資格情報を渡さず、`restore`（init）→ BuildKit → `save`（push）で、2回目のビルドが短くなるか
- **手順**: (a) rootless BuildKit（gVisor、`--oci-worker-no-process-sandbox`）で、`--import-cache type=local,src=/cache-in`・`--export-cache type=local,dest=/cache-out,mode=max`を実行する。(b) 入力と出力を分けたとき、出力が増え続けないか（同じ内容のビルドを複数回）。(c) 代表的なアプリ（Node.js・Go・Python、多段ビルドを含む）で、キャッシュのサイズと、2回目のビルド時間の短縮を計測する。(d) Dockerfileを変更したとき、キャッシュが正しく無効化されるか。(e) PSS（`baseline`＋VAP）とNetworkPolicy下で、`restore`と`save`が動くか
- **成功条件**: (a)〜(e)がすべて成り立ち、キャッシュのサイズが`BUILD_CACHE_MAX_BYTES`（既定2GiB）に収まる典型例がある
- **失敗時の影響**: BuildKitのキャッシュは見送る（ADR-0084のAddendumを「見送り」に更新。Buildpacksの方式は変わらない）
- **結果**: 未実施

## 15. ログ収集エージェントの比較と暴走対策の初期値

- **問い**: Fluent BitとOTel Collector filelogのどちらを採るか。設計書（workload-observability-design.md 9章）の初期値（行長16KiB・100行/秒・参照上限）が、実際の負荷で妥当か
- **手順**: (a) 両エージェントで、DaemonSetあたりのCPU・メモリと、namespace・Pod・コンテナ・ワークロードラベルの付与を比較する。(b) 行長の切り詰めとレート制限（超過分の破棄と、破棄件数のメトリクス）が設定で実現できるか確認する。(c) 大量出力するワークロードを動かし、VictoriaLogsのディスク増加と参照応答時間を測る
- **成功条件**: 一方が(a)(b)を満たし、(c)で初期値のまま参照のタイムアウトとディスクアラートが妥当に働く
- **失敗時の影響**: 初期値を調整する。どちらも(b)を満たさない場合は、ADR-0079の収集方式を再検討する
- **結果（一部実施 2026-10-06、kind-minerva-dev）**: Fluent Bit 5.1.3＋VictoriaLogs v1.53.0で(b)を検証した。OTel Collector filelogとの比較・CPU/メモリ計測・(c)の大量出力は**未実施**（以下はFluent Bitの検証のみ）。
  - **`env-*`だけの収集**: tailの`Path`を`/var/log/containers/*_env-*_*.log`にして、`default`のPodのログは0件。収集対象が`runtimeClassName: gvisor`のPodでもコンテナログは通常どおりホストの`/var/log/containers`に出る（`env-*`のPodはADR-0081・Pod Security上、gVisor・非rootが必須なので、試験Podもその指定で作成）
  - **ラベル付与**: `kubernetes` filter（`labels: on`、`annotations: off`）でNamespace・Pod・コンテナ・`paas.dev/workload-id`などが付く。VictoriaLogs上のフィールド名は`kubernetes.labels.paas.dev/workload-id`（ドットとスラッシュを含むフラットな名前）。`_stream_fields`にはnamespace・Pod・コンテナを指定
  - **行長の切り詰め**: Lua filterで16,384バイトに切り詰め（20,000バイトの行→16,384バイト、`truncated=true`を付与）。`tail`の`skip_long_lines`は切り詰めではなく行ごと捨てるので使わない（`buffer_max_size`は上限より大きく）
  - **ワークロード別レート制限**: Lua filterの`workload-id`ごとのトークンバケット（100行/秒、バースト500）で実現できた。1,000行/秒を30秒出すワークロードは30,001行中3,441行だけが残り（期待値は約500＋100×30）、同時に動く静かなワークロードは71行すべて残った。**破棄件数**: Fluent Bit標準の`fluentbit_filter_drop_records_total{name="lua.1"}`（全体の合計のみでワークロード別ではない）が26,560。ワークロード別の件数は、次に通った行に`dropped_before=<件数>`を付けてログ側に残す形になる（Prometheusのワークロード別メトリクスにはならない）
  - **設計への影響**: 設計書9章の「捨てた件数をPrometheusのメトリクスに出す」はワークロード別にはできず、全体の合計とログ内の`dropped_before`で代替する。ワークロード別が要る場合は別の仕組みが必要
  - **chart化の確認（2026-10-06、`deploy/helm/log-collector`）**: 新規Podのログファイルはtailの`refresh_interval`（既定60秒）の走査でしか見つからないため5秒にした。containerdは20,000バイトの行を16KiBの部分レコードに分割するので、行長の切り詰めは実際にはランタイム側で効き、Luaの切り詰めは保険になる。起動後に作られたPodは先頭から読まれ、起動前から存在するファイルは末尾から読まれる（`db`が`emptyDir`のため再起動時の再取り込みは起きない代わりに、停止中の出力は欠落しうる）
  - **(c)の負荷検証（2026-10-06、kind-minerva-dev、workerノード1台）**: `env-spike15`にgVisorのbusyboxを置き、暴走ワークロード10個（各約1,000行/秒を出力）と静かなワークロード1個（1行/秒）を約5分動かした。①レート制限: 暴走ワークロードは1個のとき約98行/秒、10個同時（workerのCPUが飽和）では各約72行/秒で上限100行/秒を超えず、静かなワークロードは全行が残った（`dropped_before`も付与）。②参照: `limit=1000`の履歴取得は直近1時間・24時間・`contains`付きのいずれも約0.3秒（タイムアウト10秒に対して十分）。③`follow`: 同一ワークロードへの同時`tail`をapiserverのservice proxy経由で5本・10本、各60秒張ったところ、全ストリームがほぼ同数の行（約77行/秒）を受け取り、エラーなし、control-planeのCPUも増えなかった（15%前後のまま）。④リソース: 約720行/秒の取り込みでfluent-bitはCPU約10%・メモリ約24MB、VictoriaLogsはCPU約1.5%・メモリ約53MB（コレクターのlimit 200Mi・VictoriaLogsのlimit 1Giに収まる）。**未確認**: ディスク使用量の増加速度（9.4万行で約0.9MBと小さくflush前の値の可能性があり、7日保持での外挿ができていない）、本番規模・複数クラスタでの`follow`、OTel Collector filelogとの比較、Prometheus側。初期値（1,000行・24時間・10秒・15分・5本・100行/秒・16KiB）はこの範囲では調整不要
  - **副産物**: VictoriaLogsのイメージはrootで動くため、`runAsNonRoot`だけではPodが起動しない（`runAsUser`・`fsGroup`が必要）。chartに反映済み（63b4f74）

## 16. テナント向けPubSubの公開経路

PubSub Serviceの設計に着手する時点で実施する（現時点ではPubSubの設計・実装は未着手）。

- **問い**: ADR-0046 Decision 6の公開経路（Traefik `IngressRouteTCP`のTLSパススルー、またはNATSのWebSocket）が成立するか
- **手順**: (a) NATSクライアント（Go等）がTLS接続時にSNIを送信し、`IngressRouteTCP`でSNIルーティングできるか確認する。(b) PROXY protocolによる接続元IPの保持（TCP・WebSocketそれぞれ。[nats-server#7924](https://github.com/nats-io/nats-server/issues/7924)の対応状況を含む）を確認する。(c) Account数を増やし、Account JWTのサイズとnats-resolverのスケール上限を測る
- **成功条件**: (a)が成り立ち、(b)で接続元IPをrate limit・監査に使える形で取得でき、(c)で想定Project数に収まる
- **失敗時の影響**: (a)が不成立ならWebSocket経由に変更し、(b)が不成立なら接続元IPによる識別を諦めるか別経路を設計する。いずれもADR-0046のDecision 6を更新する（新しいADRで置き換え）
- **結果（実施 2026-10-12、kind-minerva-dev、K8s v1.37.0、Traefik v3.7.13、nats-server v2.15.0、nats.go v1.54.0）**: **(a)(b)(c)とも成立。ただし条件が3つある**。再現は[scripts/spike/pubsub/](../../scripts/spike/pubsub)（`setup.sh`でnamespace `spike16`に専用Traefik＋NATS 2台、`scale/`が(c)）
  - **(a) SNIルーティング成立**: `IngressRouteTCP`（`HostSNI(...)`＋`tls.passthrough: true`）で`a.`・`b.`の2ホストを別のNATSへ振り分けられた。登録のないSNIはTraefikの既定証明書が返り、クライアントが検証で拒否する。**条件1: NATS側に`tls { handshake_first: true }`、クライアントに`nats.TLSHandshakeFirst()`（nats CLIは`--tlsfirst`）が必須**。NATSの既定はINFO先出しで、クライアントはINFOを待ってからClientHelloを送るため、TraefikがSNIを読めず接続がタイムアウトする（実測: `i/o timeout`）
  - **(b) 接続元IP**: **TCPは成立**。`IngressRouteTCP`の`services[].proxyProtocol.version: 2`＋NATSの`proxy_protocol: true`で、`/connz`のipが実クライアントのPod IP（10.244.1.193）になった（無効側はTraefikのPod IP）。**条件2: WebSocketでは保持できない**。nats-server v2.15.0はWebSocketリスナーでPROXY protocolを解釈せず、PROXYヘッダ付きだとTLSが`EOF`で失敗する（ヘッダ無しのWebSocketはパススルーで接続できる）。#7924は2026-10-12時点でopen。したがって接続元IPをrate limit・監査に使う前提なら**公開経路はTCP＋TLS-firstにする**。クラスタ外のロードバランサー越しの実クライアントIPは未検証（LB側のPROXY protocolとTraefik entryPointの`proxyProtocol.trustedIPs`、または`externalTrafficPolicy: Local`が要る）
  - **(c) Accountスケール**: nats-resolver `full`（`type: full`）で、Account JWT 1件は約1.0KB（signing key 1・export 1・JetStream上限つき）。pushは約5,800件/秒（20,000件で2.6秒）、JWTディレクトリは20,000件で19.6MB。メモリ（RSS）は空で16MB、JetStream未使用のAccountを5,000件で90MB、20,000件で156MB。JetStreamを有効にしたAccount（500件で接続＋Stream作成）は1件あたり約40〜90KB増え、初回接続＋Stream作成は約3ms。20,000 Account（うち500がStream保有）の再起動は2.4秒で復帰。**条件3: 既定の`limit`は1,000件**（resolverが保持するAccount数の上限）なので、`limit`を想定Project数以上に設定する。**revocationsは1件約94バイト**: 100件で10KB、1,000件で94KB、5,000件で468KB。`max_payload`既定（1MB）に当たるため、期限切れの掃除とAccountあたりの件数上限（目安1,000件）が必要
  - **(d) 関連確認**: `sync_interval`は`jetstream`ブロックのサーバー全体設定で、Stream単位の設定は無い（v2.15.0ソース）。`always`はR1ではその都度fsync、レプリケーション有（R3）ではRaftのflushでfsyncに緩和される。既定は2分。Jepsen指摘の[nats-server#7564](https://github.com/nats-io/nats-server/issues/7564)は2026-10-12時点でopen（既定は変わっていないので、`sync_interval: always`を明示する方針を維持）
  - **ADR-0046 Decision 6への影響**: 「TLSパススルー（SNI）またはWebSocket」のうち、**TLSパススルー＋TLS-firstを第一とする**。WebSocketは接続元IPが取れないため、ブラウザ等のTCPが使えないクライアント向けの補助に限る。決定の文面は更新要（ADR-0046の追記または新ADR）
  - **未検証**: 実クラスタ外からのTLS-first接続、3ノードのクラスタ構成でのJetStream付きAccount数のスケール（単一ノードでの計測）、Account数と`$SYS`購読のfan-out


## 記録の反映

各項目の結果が出たら、次の順で反映する。

1. 本書の「結果」欄に、実施日・バージョン（K8s、Cilium、gVisor、Flagger、Traefik、zot）・観測した事実を記入する
2. 「失敗時に影響する文書」を更新する。ADRの決定が変わる場合は、新しいADRで置き換える（[docs/adr/README.md](../adr/README.md)の運用に従う）
3. [application-execution-implementation-todo.md](../todo/application-execution-implementation-todo.md)の該当するPhase 0確認の項目にチェックを入れる
