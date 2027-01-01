# 大規模・負荷の実測 TODOリスト

Kind や小さな検証環境（Vultr の最小構成など）では意味のある値が出ない、規模・負荷の実測を集めたもの。各 TODO に散らばっていた未了項目の置き場であり、**実施するには大きなホスト（またはクラウドの大きい VM）を短時間借りる別の窓が要る**。

作成日 2026-12-09。**未着手**。`vultr-multicluster-test-env` の窓とは分ける（[vultr-multicluster-test-env-implementation-todo.md](./vultr-multicluster-test-env-implementation-todo.md) の「この環境では対象にしないもの」からここへ向ける）。

## 進め方の原則

1. **先に規模の目標を決める**。1 クラスタあたりの Application 数・Project 数などの目標（D7 など）が未決だと、値の良し悪しを判断できない。目標が決まるまでは測定値を「参考値」として条件つきで記録するだけにする。
2. 課金される窓は 1 回で立てて、すぐ破棄する。作成は毎回利用者の了承を取る。
3. 測定値は条件（ホストの CPU / メモリ / ディスク、件数、構成）を添えて記録する。条件の無い数字は書かない。
4. 測定ハーネスは窓の前に手元（Kind）で動作確認しておく。

## Phase 0: 前提の決定（費用 $0）

- [ ] 1 クラスタあたりの規模の目標を決める（Application / Pod / Database / Bucket の件数）。決める場所は [scalability-design.md](../architecture/scalability-design.md)
- [ ] 必要なホストの大きさを、測定ごとに見積もる（下記。Function の 10,000 件は 32GB 級）
- [ ] 費用の目安と、使う事業者（Vultr / 手元のホスト）を決める

## Phase 1: Kubernetes API・etcd

- [ ] etcd の容量と負荷（TST-09）: `e2e/devcluster/etcd_capacity_test.go` を 20,000 件規模まで拡張し、etcd の dbSize、informer のメモリ、大量 list のレイテンシを測る。1 クラスタあたりの上限の根拠にする（出典: [application-execution-implementation-todo.md](./application-execution-implementation-todo.md)、[cluster-autoscaling-implementation-todo.md](./cluster-autoscaling-implementation-todo.md)、[multi-cluster-helm-implementation-todo.md](./multi-cluster-helm-implementation-todo.md)）
  - 単一ノードの k3s は SQLite（etcd ではない）。etcd の値が要るなら k3s の `--cluster-init`（組み込み etcd）か kubeadm を使う
  - 実測済みの参考値: 3.3KB/オブジェクト（2026-10-05、Kind）

## Phase 2: 観測基盤

- [ ] Prometheus / VictoriaLogs: 50,000 Application 単位でのメモリ・ディスク（出典: [scalability-implementation-todo.md](./scalability-implementation-todo.md)）。一部実測済み（Kind の wl2、Application 1 件・Pod 7。env ネームスペース由来の系列は 59）。ここから外挿せず、実際に件数を増やして測る
- [ ] 参照の上限値・暴走対策を本番規模で再確認（[workload-observability-implementation-todo.md](./workload-observability-implementation-todo.md)。スパイク 15(c) は worker ノード 1 台で実施済み）
- [ ] Jaeger（Badger）が WSL2 のディスク読み取りを飽和させる問題は dev の罠。大規模測定は WSL2 ではなくクラウドの VM で行う

## Phase 3: Storage・Registry

- [ ] SeaweedFS: 2 クラスタ分の書き込みでの S3 / Traefik / filer の飽和点（`scripts/loadtest-seed/s3put`）。Kind では port-forward 経由で測っており、入り口の Traefik を含む本番相当の経路で測り直す
- [ ] zot: 複数レプリカ時の共有キャッシュ（永続化つきの専用 Valkey）の実測
- [ ] 帯域の再測定: ノード 3 台以上の条件（[zot-pull-through-cache-implementation-todo.md](./zot-pull-through-cache-implementation-todo.md)。2 ノードでは実施済み。3 台は wl2 のメモリ 15GB で不可）

## Phase 4: Function

- [ ] 32GB 級ホストでの 10,000 件の実測（`scripts/spike/faas/s9-configuration-only.sh create 0 10000`、`measure`）。結果でクラスタあたりの上限と配置を決める（出典: [function-implementation-todo.md](./function-implementation-todo.md)、Phase 0 の S4 / S9）

## Phase 5: 片付け

- [ ] 課金されたリソースが 0 件であることを API で確認し、実額を書く
- [ ] 測定結果を [scalability-design.md](../architecture/scalability-design.md) と各サービスの設計書に反映し、元の TODO の未了項目をこのファイルへの参照に置き換える
