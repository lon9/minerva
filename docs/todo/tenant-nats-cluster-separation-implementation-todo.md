# テナント NATS クラスタ分離 実装 TODOリスト

[tenant-nats-cluster-separation-design.md](../design/tenant-nats-cluster-separation-design.md) を実装可能な単位に分解したもの。各フェーズが RED→GREEN→REFACTOR を回せる単位。

関連: [ADR-0150](../adr/0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md)、[スパイク結果](../spikes/tenant-nats-cluster-separation-spike.md)、Storage 側の [storage-cluster-separation-implementation-todo.md](./storage-cluster-separation-implementation-todo.md)。

> 状態（2026-12-05）: スパイクと設計・ADR（accepted）、Phase 1〜3 まで実装済み。`up`→`nats` の通しと、ホストから分離 NATS への e2e（Publish・資格情報の分離）は kind で確認済み。D5・D6 を決めて実装（Phase 5・4 の一部）。残りは TLS・WL クラスタの Pod・障害時の挙動などの実機確認と、本番 Helm 統合。既定は同居のまま（分離は values で選ぶ）。

## 方針

- 同居の既定を壊さない。分離しない利用者の資源・設定は今のまま。
- Go の変更は原則なし。変更の中心は ブートストラップのスクリプト（`scripts/pubsub-dev-nats`）、チャート（`nats-tenant`、`traefik`）、values、NetworkPolicy、RUNBOOK。
- 互換性の考慮は不要（pre-release）。旧形式は残さない。
- 実クラスタの確認は kind の 2 クラスタ（`DEV_NATS_CLUSTER`。`nats-cluster-expose.yaml`）。wl2 は重いので、必要な確認のあいだだけ起動する。

## Phase 0: スパイクと決定

- [x] kind の 2 クラスタでスパイク（Go 変更なし、e2e PASS、既存 Account の再収束）
- [x] 決定 D1: LB 直（ADR-0150）
- [x] ADR-0150（proposed）・設計・本 TODO
- [x] D2・D3・D4 を確定し、ADR-0150 を accepted にする（2026-12-05）

## Phase 1: ブートストラップの 2 クラスタ対応（D4）

- [x] RED: `scripts/pubsub-dev-nats` が、Platform と NATS クラスタの 2 つの kube context を受け取り、`nats-tenant-auth` を NATS クラスタに、`nats-system-creds`・署名鍵を Platform に作るテスト（既存の `prod_test.go` に足す。fake clientset で、どの Secret がどちらに作られるかを検証）
- [x] 完成済みのセットアップを触らない性質を、2 クラスタでも保つ（片方だけ欠けているときは、作り直さずエラーにする）
- [x] 同一クラスタ（同居）の既定は今のまま（`-tenant-kube-context` 未指定なら現行の動き）
- [x] RUNBOOK: 2 クラスタでの初回手順と、片方を失ったときの手順（resolver と operator 鍵の食い違い）

## Phase 2: チャートと NetworkPolicy

- [x] RED→GREEN: `nats-tenant` の client Service に `service.type` / `loadBalancerSourceRanges` / `annotations` を値で指定できるようにする（`chart_test.go`）。既定は ClusterIP のまま
- [x] RED→GREEN: 分離時の NetworkPolicy。`adminFrom` を空にしたとき、Pod セレクタの許可が描画されず、`clientFrom`（標準の `ipBlock`。Cilium の `fromEntities` は出さない）だけで client port が開く。6222・8222 は replicas だけ
- [x] Traefik chart: `tenantnats` entryPoint・NetworkPolicy の許可・`tenant-nats-routers.yml` を、`traefik.ports.tenantnats.enabled=false` の 1 つで描画しないようにできる（`traefik/chart_test.go`）。既定は今のまま
- [x] NATS クラスタ向けの values の置き場所（`deploy/cluster/nats-cluster/`。Storage の `deploy/cluster/storage-cluster/` と同じ形）と README（LB の例、証明書、`reloader`）

## Phase 3: dev stack の `DEV_NATS_CLUSTER`

- [x] `stack.sh` に `DEV_NATS_CLUSTER=<kind cluster>` を追加（Storage の `write_storage_cluster_overlays` と同じ形）。pubsub-admin の `natsURL` / `publicNATSURL` の overlay、Platform の `nats-tenant` を入れない
- [x] `stack.sh nats`（NATS クラスタ役のクラスタに `nats-tenant` と `nats-cluster-expose.yaml` を入れる。`pre_install_nats_tenant` を 2 context 対応に）
- [x] 未設定なら overlay を消し、同居に戻る
- [x] e2e は `MINERVA_DEV_TENANT_NATS_URL`（追加済み）で接続先を指定できる。`DEV_NATS_CLUSTER` 時は stack.sh が port-forward を張る（`forward` が 127.0.0.1:14222）
- [x] RUNBOOK の kind の節（`DEV_NATS_CLUSTER` の使い方と、スパイクの罠）

## Phase 4: 実機確認（未確認の項目）

- [x] ホスト（e2e）→ 分離した NATS クラスタ（kind、port-forward 経由）: Publish が Subscriber に届く・Topic 間と Project 間の資格情報が隔離される（2026-12-05、`e2e/devcluster` の 3 件 PASS）。wl2 を NATS 役、minerva-dev を Platform にした状態。負荷が高いと nats-tenant が再起動し forward が切れる（負荷 25 未満になってから実行）
- [x] 別クラスタの Pod → NATS クラスタ（2026-12-05、kind。minerva-dev の Pod → wl2 の NodePort 30422）: 名前解決・TCP・INFO 受信まで届き、資格情報なしの接続は `Authorization Violation` で拒否される。Pod は Platform クラスタの `pubsub` Namespace のもので、本物の WL クラスタや環境 Namespace（egress 制限あり）ではない。Cilium の再起動直後は接続がタイムアウトするので、起動して数分待つ。資格情報つきの Publish はホストからの e2e で確認済み
- [ ] TLS（`tls.secretName`、`nats.<domain>` の SAN、CA の信頼。`platform-ca`）と、`TLS-first` での接続
- [ ] 3 ノード R3（kind のメモリ制約。OCI の検証環境があれば OCI で）（2026-12-09: Vultr 版でも対象外。単一ノードのため）
- [ ] Function の PubSub トリガ（dispatcher が `IssueCredentials` の URL で接続する）
- [x] D6 を決めて実装（2026-12-05）: Orchestrator の `tenantNATSCIDRs`（`allow-egress-tenant-nats`、4222 のみ）と `tenantNATSAddrs`（拒否範囲の内で ipBlock が無ければ起動失敗）。Storage の検証と共通の `validateEntranceAddrs`。RED→GREEN（`config_test.go`、`environment_resources_test.go`、orchestrator の `chart_test.go`）
- [ ] 環境 Namespace の egress の実機確認。LB の IP が `egressDenyCIDRs` の内外どちらでも Pod から届くこと（2026-12-12: `egressDenyCIDRs` の外側は Vultr で確認。内側になる構成は作っていない。[Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)）
- [ ] `minerva-operator clusters verify` の `nats` entrance が、DNS の切り替えだけで通ること

## Phase 5: 運用（障害・監視）

- [ ] 障害の確認（テストは追加済みで未通過）: `e2e/devcluster/pubsub_failure_test.go`（`MINERVA_DEV_NATS_CLUSTER_KUBECONFIG` を指定したときだけ動く。NATS クラスタの StatefulSet と pubsub-admin を実際に 0 にする）。2026-12-05 の実行は、wl2 を足した負荷（25 以上が続き 70 まで上がる）で Postgres が OOM から復旧せず、hydra が `bad connection` で落ち、認証で Skip になった。minerva-dev の Postgres と hydra が Ready で、負荷が 25 未満のときにやり直す。NATS クラスタを止める → Topic・Subscription の RPC は成功、`PublishMessage` は失敗、復旧後に収束。Platform を止める → 既存の資格情報での送受信が続く
- [x] D5 を決めて実装（2026-12-05）: NATS クラスタ内の Prometheus と federation。chart に `metrics`（prometheus-nats-exporter の sidecar、`paas.dev/scrape` 注釈、`networkPolicy.metricsFrom`）、`deploy/cluster/nats-cluster/prometheus-values.yaml`、README。chart_test と nats_cluster_test で RED→GREEN
- [x] D5 の実機確認: exporter の実イメージを入れ、NATS クラスタの Prometheus から Platform へ federation で系列が届くこと。NATS 用のアラート規則（JetStream 容量など）は要否を実機の系列を見て決める（2026-12-12: Vultr の窓で 74 系列が federation で届くことを確認。警告は足すと決め、exporter の系列ではなく pubsub-admin の `minerva.pubsub.nats.storage.reserved_ratio` で実装した。[Vultr の TODO](./vultr-multicluster-test-env-implementation-todo.md) の同名の項目）
- [ ] 警告が Platform の通知基盤に届くことの確認（NATS クラスタ単独で黙って詰まらない）
- [x] RUNBOOK: NATS クラスタの障害時の症状別の表（2026-12-05）。Converger の再収束時間の目安は実測が無いので未記載（実機確認の後に足す）

## Phase 6: 本番 Helm 統合とドキュメント

- [ ] OCI の構成（`deploy/infra/vultr/wire`）に NATS クラスタ版を足す（`coredns-custom` の向き先を LB に）（2026-12-09: OCI のアカウント停止により [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で確認する）
- [ ] cluster-topology-design 3.5 と storage-cluster-separation-design 7 章の「PubSub は Platform に残す」を、本書への参照に直す（本変更で済み）
- [x] 既存データがある場合の切り替え手順（設計 5 章、RUNBOOK に記載。2026-12-05。実機での通しは未確認）
- [ ] 設計の状態を「実装済み」に更新

## 未確認・注意

- 負荷時に `stack.sh forward` が `lost connection to pod` で落ちる。再起動で復旧する。
- スパイクの kind は NodePort + Cilium の `fromEntities: world` で代用した。本番は LB 経由なので該当しない見込み。
- Converger の再収束はクラスタ間のレイテンシに比例して伸びる（SCALE-018）。同一リージョンを前提とし、別リージョンの実測は無い。

## Vultr の窓での確認（2026-12-12）

- 専用 NATS クラスタ（hostPort 4222、Let's Encrypt 本番、TLS-first）で実 NATS の e2e と停止・復旧が通った。
- 3 ノード R3、LoadBalancer と PROXY protocol は未確認（単一ノード・hostPort のため）。
- `join` は NATS クラスタの NetworkPolicy を更新しない（未修正）。
出典は [Vultr の窓の記録](./vultr-multicluster-test-env-implementation-todo.md)（2026-12-12）。
