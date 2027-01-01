# ADR-0119: Databaseのクラスタ外接続は`externalAccess`のopt-inとし、TraefikのSNIパススルー・IP許可リスト・接続数制限で受ける

**Date**: 2026-10-17
**Status**: proposed
**Deciders**: lon9

[ADR-0117](./0117-database-connection-in-cluster-only-with-secret-reference-and-credentials-permission.md)はv1の接続をクラスタ内に限り、外部接続を後続のADRに送った。経路の成否（TraefikがPostgresのTLS開始を扱えるか）は実機で確かめるまで決められないため、**proposedのまま**にする（[ADR-0046](./0046-tenant-pubsub-hybrid-exposure.md)・[ADR-0106](./0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)の公開経路と同じ扱い）。スパイクは未実施。

## Context

ローカルの`psql`・マイグレーション実行・BIツールからDatabaseに繋ぎたい需要は確実にある。一方でPostgresを公開インターネットに出すとスキャンと総当たりの標的になり、ADR-0002の「AuthN・rate limitはGatewayが担う」原則も、L4のパススルーでは効かない。

PostgreSQLのTLSは、既定ではTCP接続後に平文の`SSLRequest`（8バイト）を送り、サーバーが`S`を返してからTLSのClientHelloを送る。SNIはその後に初めて見えるので、**素のL4パススルーではSNIでルーティングできない**。解決は(a) プロキシが`SSLRequest`を肩代わりする、(b) クライアントがPostgreSQL 17以降の直接TLS（`sslnegotiation=direct`、ALPN `postgresql`）を使う、のいずれか。

## Decision

1. **opt-in**: `Database`に`externalAccess`（既定オフ）を持たせ、オンにしたDatabaseだけ外部経路を作る。オンにするのは`database.update`、変更は監査ログ（`database.database.update`の`changed_fields`）に残す。
2. **経路**: Traefikの`IngressRouteTCP`（`tls.passthrough: true`）を専用のTCP entryPointに置き、`HostSNI(`<database-id>.db.<基底ドメイン>`)`でDatabaseごとに振り分ける。Traefikは暗号化を終端せず、証明書はCNPGのサーバー証明書をそのまま使う。DNSはワイルドカード`*.db.<基底ドメイン>`。
3. **サーバー証明書**: 外部ホスト名をCNPGの`spec.certificates.serverAltDNSNames`に足し、利用者は外部でも`sslmode=verify-full`で繋ぐ。`GetConnectionInfo`は外部ホスト名のURIも返す。
4. **IP許可リスト**: `externalAccess.allowedCIDRs`を**必須**にし、空や`0.0.0.0/0`は拒否する。Traefikの`ipAllowList`（TCP middleware）で強制する。接続元IPを保つため、PROXY protocolまたは`externalTrafficPolicy: Local`が前提（PubSubのスパイク16と同じ論点）。
5. **接続数制限**: Traefikの`inFlightConn`（TCP middleware）で接続元IPごとの同時接続数を絞る。Postgres側の`max_connections`（プランで決まる）が最終的な上限。
6. **資格情報**はクラスタ内と同じ（`database.credentials.read`、呼び出しごとに監査）。外部専用のロールは作らない。

## 未実装（2026-12-19時点）

スパイク（kind・Cilium、2026-10-31）だけが済んでいる。次は全て未実装で、`externalAccess`はコード・protoのどこにも無い。

- [ ] `Database`の`externalAccess`（既定オフ、`database.update`で変更、監査に`changed_fields`）
- [ ] TraefikのTCP entryPointと、Databaseごとの`IngressRouteTCP`（`tls.passthrough`、`HostSNI`）
- [ ] CNPGの`serverAltDNSNames`への外部ホスト名の追加と、`GetConnectionInfo`の外部URI
- [ ] `allowedCIDRs`の必須検証（空・`0.0.0.0/0`を拒否）と`ipAllowList`の強制
- [ ] 接続数制限（`inFlightConn`）
- [ ] 接続元IPの保持（PROXY protocolまたは`externalTrafficPolicy: Local`）を本番相当のLBで確認

## Alternatives Considered

### Alternative 1: `minerva database connect`のトンネル（CLIがkube経由で中継）
- **Pros**: 公開面を増やさない。認証は既存のIAMを使える。
- **Cons**: BIツールなどCLIを挟めない接続元に使えない。コントロールプレーンを通す中継の設計と負荷が要る。
- **Why not**: 需要が確認できてから、外部公開の代替として別に検討する。

### Alternative 2: 常時公開（opt-inにしない）
- **Pros**: 設定が要らない。
- **Cons**: 全Databaseが標的になる。IP許可リストを強制できない。
- **Why not**: 安全側の既定を崩す。

### Alternative 3: PgBouncer（CNPG `Pooler`）を公開面にする
- **Pros**: 接続数を集約できる。
- **Cons**: transaction poolingがセッション状態を壊す（ADR-0117・スパイクD7）。Podが1つ増える。
- **Why not**: 公開のためだけに足す理由がない。

## Consequences

### Positive
- 需要のあるDatabaseだけ、IP許可リスト付きで外部から繋げる。
- 既存のTraefikで受けられ、新しいL4プロキシを足さない。

### Negative
- ワイルドカードDNSと、TCP entryPoint（5432）の公開が要る。
- 接続元IPを保つ構成（PROXY protocolまたは`Local`）に依存する。

### Risks
- **TraefikがPostgresの`SSLRequest`を扱えない場合、PostgreSQL 17未満のクライアントは繋がらない**。緩和: スパイクでTraefikのバージョンと`sslmode`/`sslnegotiation`の組み合わせを確かめ、成立しなければ直接TLSのみ対応（クライアント側の要件として明記）にするか、Alternative 1に倒す。
- 接続元IPが保たれない構成では`allowedCIDRs`が効かない。緩和: IP保持を前提条件にし、保てない環境では`externalAccess`を拒否する。

## 検証項目（スパイク）

2026-10-18: スパイクを先に行い、通ればaccepted化して実装する方針にした。項目1・3・4はdevのkind（`make dev FEATURES=application`）で実機と同じ結果が得られる。**項目2はkindでは完全に確認できない**: 送信元IPがDockerブリッジ・WSL2のNATで書き換わるため、kindでは許可リストの判定ロジック（Traefikに届いたIPが一致すれば通り、しなければ拒否）までを確認し、実クライアントIPの保持（PROXY protocol／`externalTrafficPolicy: Local`／Ciliumのロードバランサ設定）は本番相当のロードバランサで別に確認する。

1. 現行のTraefikで、`HostSNI`によるPostgresのTLSパススルーが`sslmode=verify-full`（PostgreSQL 16のlibpq）と`sslnegotiation=direct`（17以降）の両方で成立するか。
2. `ipAllowList`が実際の接続元IPで効くか（PROXY protocol／`externalTrafficPolicy: Local`）。
3. `inFlightConn`が接続数を期待どおり絞るか。
4. `serverAltDNSNames`の追加でCNPGがサーバー証明書を再発行し、再起動なしで反映されるか。

## スパイク結果（2026-10-31、kind・Cilium）

使い捨てのNamespaceに、本番と同じTraefik（v3.7.13）をfile providerで立て（TCP entryPoint 5432、`HostSNI`＋`tls.passthrough`、`ipAllowList`、`inFlightConn`）、CNPGのCluster（PostgreSQL 18、`serverAltDNSNames`あり）を後ろに置いた。クライアントは`postgres:16-alpine`と`postgres:17-alpine`のpsql（`hostaddr`で経路を固定し、`host`でSNIと証明書検証の名前を与えた）。

1. **成立した。** 既定のネゴシエーション（`SSLRequest`）のPostgreSQL 16・17、17の`sslnegotiation=direct`のいずれも、`sslmode=verify-full`で`select`が通り、`pg_stat_ssl.ssl`は真だった。TraefikはPostgresの`SSLRequest`を扱える。SNIが違うホスト名は、既定でも直接TLSでも遮断される（EOF／`no application protocol`）。よって「PostgreSQL 17未満は繋がらない」リスクは、この版のTraefikでは当たらなかった。
2. **判定ロジックは正しい。実接続元IPの保持は未確認。** 許可CIDRに接続元Podを含めると通り、含めないと遮断された（クラスタ内ではTraefikが見る送信元はPodのIPそのもの）。外部LBの先で実IPが保たれるか（PROXY protocol／`externalTrafficPolicy: Local`）は、本番相当のLBでの別確認が要る。
3. **効く。** 同一IPから5本の同時接続で、`inFlightConn.amount: 3`のとき3本が通り2本が遮断された。解放後の新規接続は通る。
4. **効く。** `serverAltDNSNames`に名前を足すと、数秒で新しい名前が`verify-full`で通った。Podのuid・再起動回数・起動時刻は変わらず、再起動なしで反映された。

残る未確認: 外部LBの先での接続元IP、TCP entryPoint（5432）の公開とワイルドカードDNS、`IngressRouteTCP`（CRD）経由での同じ結果（今回はfile providerで代替した）、Orchestratorが`externalAccess`から`serverAltDNSNames`・ルートを生成する実装。
