# ADR-0150: テナントNATSを別クラスタに置く構成は、LoadBalancer直の入り口と、同じホスト名のDNS切り替えで作る

**Date**: 2026-12-05
**Status**: accepted
**Deciders**: lon9

## Context

テナントNATS（`nats-tenant`、ADR-0045・0106）はPlatformクラスタの中にあり、ワークロードクラスタからはPlatformのTraefik（`tenantnats` entryPoint、TLS passthrough）経由で届く。Account数が増えるとメモリ（8,000 Accountで約2.3GiB）とJetStreamのディスクをPlatformのNodeと取り合い、NATSの障害・再収束の負荷もPlatformに及ぶ。Storageは別クラスタに置けるようになった（[ADR-0149](0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md)）ので、テナントNATSも同じ選択肢を用意したい。

2026-12-05のkindスパイク（[結果](../spikes/tenant-nats-cluster-separation-spike.md)）で、Goの変更なしに、pubsub-adminの2つの設定値の向き直しとSecretのコピーだけで動くと確認した。実装にあたり、入り口・名前・秘密材料の置き場所を決める必要がある（[設計](../design/tenant-nats-cluster-separation-design.md)6章）。

## Decision

1. **入り口はNATSクラスタのLoadBalancer Serviceに直接つなぐ（D1）。Traefikは置かない。** NATSはTLSを自分で終端し、認証もNATSのJWTが担う。Traefikは中身を見ないTCP中継にしかならないため、Pod・設定・障害点が増えるだけになる。Storage（HTTPでTLS終端とルーティングが要った）とは事情が違う。
2. **クラスタ間はNATS自身のサーバーTLSのみ（D2）。** チャートが`tls.secretName`を必須にしている現状のまま。mTLSは使わない（認証はJWT）。到達元は、LoadBalancerの`loadBalancerSourceRanges`とNetworkPolicyで絞る。
3. **ホスト名は変えない（D3）。** `nats.<domain>`のDNS（公開側とPlatform内のCoreDNS）をNATSクラスタのLoadBalancerに向け直す。証明書のSANと、利用者が受け取る`IssueCredentials`のURLは変わらない。分離時はPlatformのTraefikの`tenantnats` entryPointとルーターを描画しない。
4. **秘密材料は2クラスタに分けて置く（D4）。** operator材料（`auth.conf`・`operator.jwt`）はNATSクラスタ、`sys.creds`と署名鍵・operator identity鍵はPlatformに置く。ブートストラップのスクリプトを2クラスタ対応にする。
5. **向き先の共通値は作らない。** 利用者はpubsub-admin（`natsURL`と`publicNATSURL`）だけで、Storageのような10か所超の散在がないため。

## Alternatives Considered

### Traefik（TCP SNI passthrough）をNATSクラスタにも置く
- **Pros**: StorageのADR-0149とそろう。将来、セル別ホストをSNIで振り分けられる。
- **Cons**: TLSは終端されず、ルーティングも1ホストだけで、Traefikに得られるものがない。Pod・chart・NetworkPolicyが増える。
- **Why not**: 追加するものに見合う利益がない（省リソース優先の方針）。セル化はその時に決める。

### Platformのtraefikを中継に残す（二重ホップ）
- **Pros**: 公開の入り口が今のまま。ワークロードクラスタ側の設定が変わらない。
- **Cons**: データ経路にPlatformが残り、帯域と障害がPlatformに及ぶ。分離の目的（隔離）を損なう。
- **Why not**: 目的に反する。

### mTLSで到達元を絞る
- **Cons**: 証明書の発行・更新の運用が増える。認証はJWTが担うので得られるものが小さい。
- **Why not**: LoadBalancerの送信元制限とNetworkPolicyで足りる。

## Consequences

### Positive
- Goの変更なしで、`values`の切り替え（pubsub-adminの2値、DNS）で選べる。同居が既定のまま。
- PlatformのNodeからNATSのメモリ・ディスクが外れる。Platformが落ちてもNATS上の既存のメッセージ経路は動き続ける。NATSが落ちてもTopic・SubscriptionのRPCは行を書くだけなので成功し、後で収束する。
- メッセージの経路にPlatformのTraefikが入らない。

### Negative
- クラスタを1つ足す運用が増える（OSSの最小構成では同居を選ぶ）。
- operator材料とPlatformの秘密を2クラスタで揃える手順が増える。片方だけ作り直すと、Resolverとoperator鍵が食い違う。
- LoadBalancerのない環境（ベアメタルなど）では、NodePortや別の手段が要る。

### Risks
- Converger（5分ごとに全Accountを再署名してpush、SCALE-018）が、クラスタ間のレイテンシで伸びる。同一リージョンを前提とし、別リージョンは対象外とする。
- 環境NamespaceのegressがLoadBalancerのIPを拒否範囲に含めると届かない（ADR-0081）。Storageと同じ検証が要る。
- テナントNATS自体を複数に分ける（スケーラビリティレビューの未決事項D-11）は別の問題。`pubsub_accounts`への`cell`列の追加は、必要になった時に行う（リリース前でDBの直接編集が許されるため、先に入れない）。
