# `clusters join` / `clusters remove` と分離構成 設計

状態: 実装済み（2026-12-12。P1〜P3。P4は作らないと決定）。実クラスタでは未確認で、次の Vultr の窓で確認する

`minerva-operator clusters join` / `remove`（[join の設計](cluster-autoscaling-join-design.md)、[ADR-0147](../adr/0147-create-and-join-workload-clusters-from-the-operator-side-cli.md)）を、次の 2 つの構成で使えるようにする。

- Storage クラスタと Tenant NATS クラスタを分けた構成（[ADR-0149](../adr/0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md)、[ADR-0150](../adr/0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md)）
- `deploy/infra/vultr/wire/wire.sh` で配線した構成

## 1. 窓で分かったこと（2026-12-12）

`wire.sh` で配線した分離構成で `bare` を `join` し、次の手直しをして通した（[Vultr の TODO](../todo/vultr-multicluster-test-env-implementation-todo.md)）。

| # | 起きたこと | 手直し |
|---|---|---|
| P1 | `guard.platform-layers` が不合格。`platform/values` に、`join` が生成する項目がある | 項目を手で外した |
| P2 | `join` は Storage と NATS の公開アドレスを知らない。生成する `egressPortLimits` に含まれず、稼働中の制限を外す変更は拒否された | 2 つのアドレスを Platform の `publicAddresses` に足した |
| P3 | 分離した NATS クラスタの NetworkPolicy（`clientFrom`）に、新しいクラスタが入らない | 公開 IP を手で足した |
| P4 | `guard.connected-clusters` は、接続済みの全クラスタの設定と生きた kubeconfig を求める。失われたクラスタがあると進めない | DB と Secret を手で直してから `remove` した |

P4 の手直しに使った「Project が載ったクラスタを `remove` する」は、この設計の対象にしない（5 章）。

## 2. P1: `wire.sh` と `join` で値の持ち主をそろえる

`join` が生成する項目（`project-admin` の `clusters` と `defaultClusterUnused`、`iam-admin` の `clusterCA.configMapName`、各サービスの `kubeClusters` の 3 項目、orchestrator の `egressPortLimits`）を、利用者の層に置かない。

**案（推奨）:** `wire.sh` がこれらを `<ID>/generated/` に書き、`wire.sh env` は `MINERVA_GENERATED_VALUES_DIR` を設定する。`join` は実行のたびにこの層を作り直すので、後からの `join` がそのまま引き継ぐ。リリース前なので、既存の値ディレクトリの移行は用意しない。

採らない案: 利用者の層の値が生成する値と同じなら許す。クラスタを足すと一覧が変わるので、`join` のその実行で食い違う。

## 3. P2: 専用クラスタのアドレスを接続情報に持つ

設定ファイルと `platform/connection.yaml` の `separateStorage`（真偽値）を、専用クラスタの記述に置き換える。

```yaml
platform:
  domain: minerva.example
  publicAddresses: [203.0.113.10]
  storage:                 # 省略すると Platform が S3 を持つ
    publicAddresses: [203.0.113.20]
  nats:                    # 省略すると Platform が Tenant NATS を持つ
    publicAddresses: [203.0.113.30]
```

`Inventory.EgressPortLimits` は、`wire.sh` の `mc_egress_port_limits` と同じ形にする。

| 宛先 | ポート |
|---|---|
| Platform | 80、443。`nats` が無ければ 4222 も |
| Storage クラスタ | 443 |
| NATS クラスタ | 4222 |
| ワークロードクラスタ | 80、443 |

同じアドレスは、今と同じようにポートをまとめる。`PlatformEntrances` と、`verify` の到達先も同じ記述から作る。

## 4. P3: NATS クラスタの接続元

`join` / `remove` は、NATS クラスタへの接続元の許可を 2 か所で変える必要がある。事業者のファイアウォールと、chart の NetworkPolicy（`networkPolicy.clientFrom`）である。

- **ファイアウォール:** 工程 3 の許可の一覧は、今も `nats.<domain>:4222` と `s3.<domain>:443` を含むが、宛先の `to` は `platform` である。専用クラスタがある場合は `to` を `nats` / `storage` にして、`mode: hook` のフックが正しいノードを開けられるようにする。
- **NetworkPolicy（案 A、推奨）:** `join` が NATS クラスタの kubeconfig と値ディレクトリを受け取り（`--connected-config` と同じ指定の仕方）、`nats-tenant` の `clientFrom` を接続情報から生成して適用する。`remove` は外す。一覧が接続情報と常に一致する。代わりに、`join` が変更するクラスタが 1 つ増え、そこでの `helm upgrade` の失敗を考える必要がある。
- **案 B:** `join` は適用せず、足すべき CIDR を表示して、適用を確認するフラグ（`--network-admitted` と同じ扱い）を求める。実装は小さいが、忘れると新しいクラスタの Pub/Sub だけが失敗する。
- **採らない案:** `clientFrom` を全世界にしてファイアウォールだけで守る。NATS は認証があるが、二重の境界の片方が無くなる。

どの案でも、許可する相手は、登録済みのワークロードクラスタのノードと Platform のノードの公開アドレスだけにする。

## 5. P4: 到達できないクラスタがあるとき

`egressPortLimits` は、全ワークロードクラスタの orchestrator に入る。到達できないクラスタには適用できない。

**案:** `join` / `remove` に `--skip-unreachable <ID>` を足す。使える条件と、残る状態は次のとおり。

- 指定できるのは、そのクラスタが `ACTIVE` でない（`DRAINING` にしてある）場合だけ。失われたクラスタは、先に `DRAINING` にする。
- そのクラスタの orchestrator は変えず、適用していないことを出力と `platform/pending.yaml` に記録する。次の `join` / `remove` は、記録があるのに `--connected-config` も `--skip-unreachable` も無ければ失敗する。
- **残るリスク:** 後でそのクラスタが戻ると、テナント Pod の制限が古いままで、新しいノードの公開アドレスの 80 と 443 以外にも通信できる（拒否範囲に無い公開アドレスは、制限が無ければ全ポートが開く）。ファイアウォールが許可していないポート（6443、10250）は届かない。戻ったら `--connected-config` を付けて再実行して直す。

最も安全なのは、今のまま全クラスタを求めることである（失われたクラスタは [ADR-0140](../adr/0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md) に従って同じクラスタを復元してから進める）。復元できないクラスタを抱えたまま容量を足したい場合にだけ、この案が要る。

Project が載ったことのあるクラスタの登録の削除は、対象にしない。[ADR-0140](../adr/0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md) は、失われたクラスタを同じものとして復元する前提である。

## 6. 実装の順序とテスト

1. P2: `clusterconfig` と `clustervalues`（`EgressPortLimits`、接続情報、`PlatformEntrances`）。単体テストで、分離構成の結果が `wire.sh` の `mc_egress_port_limits` と一致することを確かめる。
2. P1: `wire.sh` が生成の層に書く。`deploy/infra/vultr/wire` のテストで、書いた値ディレクトリが `PlatformLayerConflicts` を通ることを確かめる。
3. P3: 工程 3 の宛先と、`nats-tenant` の `clientFrom` の生成。
4. P4: `--skip-unreachable`。
5. Kind の分離構成（`DEV_NATS_CLUSTER`）で `join` を通す。公開アドレスによる制限が変わる適用は、実機の窓で確かめる。

## 7. 決定と実装（2026-12-12、利用者の決定）

- **P3 は案 A**（`join` が NATS クラスタの NetworkPolicy を適用する）。実装では、`clientFrom` を生成せず、chart に `join` が持つキー `networkPolicy.clusterClientCIDRs` を足し、`clientFrom` に並べて許可する。values の層はリストを丸ごと置き換えるので、`clientFrom` を生成すると、`wire.sh` が足す VPC 内のアドレスや管理者の端末の範囲が消える。
  - 値は `<valuesDir>/nats/generated/nats-tenant.yaml` に書く。NATS クラスタのディレクトリ名は `nats` に固定し、クラスタの ID の `nats` と `storage` を予約した。
  - `join` は `platform.nats.kubeconfigFile`、`remove` は `--nats-kubeconfig` で NATS クラスタに接続する。
  - 適用の前に `helmfile template` の結果を稼働中と比べる（`guard.tenant-nats`）。StatefulSet のコンテナと ConfigMap が変わる場合と、今の許可の相手（削除するクラスタの分を除く）が消える場合は、何も変更せずに失敗する。
  - 事業者のファイアウォール（LoadBalancer の `loadBalancerSourceRanges` を含む）は、許可の一覧（`to` が `nats` / `storage`）で利用者かフックが開ける。
- **P4 は作らない。** 到達できないクラスタがあると `join` / `remove` は進めないので、[ADR-0140](../adr/0140-workload-cluster-loss-recovers-only-by-restoring-the-same-cluster.md) に従って同じクラスタを復元してから実行する。
- **P1:** `wire.sh` の値ディレクトリ（`$STATE/work`）が、そのまま `join` の `valuesDir` になる。`connection.yaml` は書かないので、`join` の前に `clusters record-connection` を接続済みのクラスタごとに実行する。`join` が tofu に無いクラスタを足した後の `wire.sh values` は、生成の層を書き換えない。
- 6 章の 5（Kind の分離構成で `join` を通す）は実施していない。
