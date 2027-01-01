# ADR-0046: テナント向けPubSubは管理系をgRPC API、データ系をスコープ付き短命認証情報によるNATS直接接続とする（ハイブリッド）

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude

## Context

将来、テナント向けのPubSubプロダクト（ユーザーがtopicやsubscriptionを作って使うもの）を提供する。基盤は[ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)のNATS JetStreamで、1 Project = 1 NATS Accountとする。

一方、[ADR-0002](0002-traefik-as-edge-gateway.md)はTraefikを「外部からの唯一のエントリポイント」とし、その責務をAuthN・TLS終端・rate limitに限定して、AuthZは各サービスがIAM Authzに問い合わせる方針を採っている。テナントにNATSをどう見せるかで、この前提との関係が変わる。

## Decision

**管理系をgRPC API、データ系をNATS直接接続とするハイブリッド**にする。

1. **管理系**: topic/subscriptionの作成・削除、クォータ設定、認証情報の発行は、PubSub ServiceのgRPC APIとして提供する。Traefik経由で、IAM AuthzのCheckPermissionを使う標準パターンに従う
2. **データ系**（publish/consume）: テナントのNATSクライアントがTenantクラスタへ直接接続する
3. **認証情報**: PubSub Serviceが、IAM認可の後に、Accountのscoped signing keyで署名した**短命のuser JWT**を発行する。クライアントはNKeyを自身で生成し、公開鍵のみをサービスへ渡す。権限は当該Projectの対象subjectに最小化する。有効期限の具体値は、PubSub Serviceの設計時に決める
4. **失効**: 短命であることを主とし、必要に応じてAccount JWTのrevocation listを更新・pushする（`nats-resolver`）
5. **Account**: Project作成に連動してPubSub Serviceが作成する。Account上限（ADR-0045）は必須
6. **公開経路**: Traefik `IngressRouteTCP`によるTLSパススルー（SNIルーティング）、またはNATSのWebSocketを用いる。この経路ではTraefikはL4のパススルーに徹するため、AuthNはNATSのJWT、rate limitはAccount上限とNATSの接続制限が担う。**これはADR-0002の「AuthN・rate limitはGatewayが担う」原則に対する、この経路に限った例外**であり、ADR-0002自体は変更しない
7. **利用量計測**: NATSの`/accstatz`または`$SYS`イベントを、Metering/Billing Serviceへ渡す
8. **署名鍵の保管方式**は本ADRでは確定しない（PubSub Serviceの設計時に決める）。第一候補は、監査ログのアーカイブ署名鍵（[ADR-0044](0044-audit-log-storage-strategy.md)、2026-10-03決定）と同じ方針とする: K8s Secretに置き、署名はインターフェースの背後に隠して、将来のKMSサービスへ差し替えられるようにする。control-plane-architecture.md 234行目の外部認証情報の問題（テナントの他社クラウド向け）とは切り離す

## Alternatives Considered

### Alternative 1: NATSを直接公開し、Accountの認証情報をそのまま配布する（A）
- **Pros**: 最も単純で高速。NATSのネイティブ機能をそのまま使える
- **Cons**: 認可判断が認証情報の発行時のみになる。プロダクトのAPIがNATSプロトコルに固定される。管理操作もNATS経由になり、IAM・監査・Meteringとの一貫性が弱い
- **Why not**: 管理系をIAM Authzの標準パターンに載せられない

### Alternative 2: PubSub ServiceがgRPCのAPIファサードとして全メッセージを中継する（B）
- **Pros**: Traefik・IAM・Meteringと最も一貫する。テナントがNATSを見ない。バックエンドを差し替えられる
- **Cons**: 全メッセージがサービスを経由するため、CPU・メモリを消費し負荷点になる。ackの期限・DLQ等をJetStreamへ自前で写像する実装が必要になる
- **Why not**: 省リソース優先の方針に合わない。ユーザーがハイブリッド（C）を選択した。Bの一貫性は、管理系のgRPC化で大部分を確保できる

## Consequences

### Positive
- データ系が最短経路になり、リソース効率が高い
- 管理系はIAM Authz・監査ログ・Meteringと既存パターンで一貫する
- NATS Accountにより、テナント分離とクォータがブローカー側で担保される

### Negative
- 公開されるNATSの攻撃面が残る（TLS必須、接続数・payload・slow consumerの制限が必要）
- 短命JWTのため、有効期限内の権限縮小は即時には反映されない（revocation listのpushで補う）
- ADR-0002の原則に対する例外経路が1つ増える

### Risks
- PROXY protocolによる接続元IPの保持は**スパイク16（2026-10-12）でTCPのみ成立を確認**。WebSocketはnats-server v2.15.0がPROXY protocolを解釈せず保持できない（[#7924](https://github.com/nats-io/nats-server/issues/7924)はopen）。接続元IPをrate limit・監査に使うため、公開経路の第一はTCP＋TLSパススルーとし、WebSocketはTCPが使えないクライアント向けの補助とする
- Traefik `IngressRouteTCP`のTLSパススルーには、クライアントがSNIを送信する必要がある。スパイク16で成立を確認したが、**NATS側`handshake_first: true`・クライアント側TLS-first（`nats.TLSHandshakeFirst()`）が必須**（既定のINFO先出しではTraefikがSNIを読めず接続できない）。詳細は[application-execution-spike-plan.md](../spikes/application-execution-spike-plan.md)の16
- ADR-0045のJetStream耐久性に関するRisksが、テナント向けSLAに直結する。Tenantクラスタの採用前に、最新の状況を確認する
- Account数・Account JWTサイズのスケール上限は未検証

## Related

- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md): ブローカー選定、Accountモデル、クラスタ分離
- [ADR-0002](0002-traefik-as-edge-gateway.md): Edge Gateway。本ADRのデータ系公開経路は、その原則に対する限定的な例外

## Addendum (2026-10-03): proposedのままにする理由と解除条件

Decision 1〜5の方針（管理系gRPC＋データ系NATS直接接続）自体は検証結果で覆る性質が弱いが、**Decision 6の公開経路**がTLSパススルーのSNI・接続元IP保持の検証結果で変わりうる（TLSパススルーが使えなければWebSocketになる）ため、自己完結の基準を満たさず、proposedのままにする。また、PubSubプロダクト自体が未設計で、前提のADR-0045もproposedである。

解除条件: [スパイク16](../spikes/application-execution-spike-plan.md)（公開経路の検証。PubSub Serviceの設計着手時に実施）の結果を反映し、PubSub Serviceの設計でJWTの有効期限・署名鍵の保管・失効の運用を決めたうえで、ADR-0045とあわせてacceptedにする。JetStreamの耐久性（ADR-0045 Risks）は、ADR-0045側のリスクとして引き続き扱う。
