# テナント NATS を別クラスタに置くスパイク

状態: スパイク結果（2026-12-05、ブランチ `spike/tenant-nats-separate-cluster`）。設計・ADR は未作成。
入り口は **LoadBalancer 直（Traefik を挟まない）** と決定済み。kind では NodePort で代用した。

## 構成

- Platform（`minerva-dev`）: pubsub-admin、Postgres、署名鍵 Secret、`nats-tenant` は 0 レプリカに縮退。
- NATS クラスタ（kind の `minerva-dev-wl2`）: `deploy/helm/nats-tenant` をそのまま入れ、
  `nats-cluster-expose.yaml`（NodePort 30422 + Cilium の `world` 許可）で公開。
- 変更した設定は 3 つだけ: Platform の `nats-tenant-auth` Secret を NATS クラスタへコピー、
  pubsub-admin の `config.natsURL` と `config.publicNATSURL` を
  `nats://minerva-dev-wl2-control-plane:30422` に向け直し、Platform の `nats-tenant` を縮退。

## 確認できたこと

| 項目 | 結果 |
|---|---|
| Go のコード変更 | 不要（pubsub-admin・チャートは無変更） |
| 既存 Account の再収束 | pubsub-admin 再起動だけで、DB の全 Account の JWT と JetStream が新クラスタに作り直された（手作業なし） |
| e2e（`TestPubSubOnKindStack_*` 3 件） | PASS。発行 → publish → subscribe、Topic 間・Project 間の隔離を新クラスタ越しに確認 |
| Platform の Pod → NATS クラスタ | `default` と `function`（dispatcher の名前空間）から client port に到達 |
| pubsub-admin のログ | 切り替え後に warn / error なし |

## 未確認

- ワークロードクラスタの Pod → NATS クラスタ（wl2 を NATS 用にしたため、他のワークロードクラスタが無かった）
- TLS（kind は平文。本番は `tls.secretName` 必須で、証明書の SAN は `nats.<domain>`）
- NATS クラスタ 3 ノードの R3
- Function の PubSub トリガの実接続（トリガ無し。dispatcher は公開 URL を `IssueCredentials` から受けるので、URL 切り替えだけで足りる見込み）
- 環境 Namespace の egress（IP が `egressDenyCIDRs` の内か外か）

## 気づいたこと

- operator 材料（`auth.conf` / `operator.jwt`）は NATS クラスタ、`sys.creds` と署名鍵は Platform に要る。
  `scripts/pubsub-dev-nats -production` は 1 クラスタ前提なので、今回は Secret を手でコピーした。ここが実装の中心。
- `nats-tenant` の `networkPolicy.adminFrom`（Pod セレクタ）はクラスタをまたぐと効かない。空にして `clientFrom` の ipBlock に寄せた。
- e2e は `MINERVA_DEV_TENANT_NATS_URL` で接続先を上書きできるようにした（Service の有無と port-forward を見ない）。
- 負荷時に `stack.sh forward` が `lost connection to pod` で落ちることがある。再起動で復旧する。

## 元に戻す

```sh
kubectl --context kind-minerva-dev -n nats-tenant scale sts nats-tenant --replicas=1
helm --kube-context kind-minerva-dev upgrade pubsub-admin deploy/helm/pubsub-admin -n pubsub --reuse-values \
  --set config.natsURL=nats://nats-tenant.nats-tenant.svc.cluster.local:4222 \
  --set config.publicNATSURL=nats://nats-tenant.nats-tenant.svc.cluster.local:4222
```
