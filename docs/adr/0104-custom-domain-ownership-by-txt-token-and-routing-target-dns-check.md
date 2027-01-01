# ADR-0104: カスタムドメインの所有権はTXTトークンで証明し、ルーティング先のDNSが向いてから初めて実体化する

**Date**: 2026-10-09
**Status**: accepted
**Deciders**: lon9, Claude

## Context

カスタムドメインをテナントに許すと、次の攻撃・事故が起きうる。

- 他人のドメイン（`www.victim.com`）を勝手に自分のApplicationに結びつける。DNSが向いていなくても、のちに向いたときに乗っ取りが成立する
- サブドメイン乗っ取り（subdomain takeover）: 利用者が自分のApplicationとドメインを削除したが、DNSのCNAMEは当プラットフォームを指したまま。別のテナントが同じホスト名を請求すると、他人のドメインで配信できてしまう
- 検証前に証明書の発行を始め、ACMEの失敗を繰り返してレート制限を消費する（Let's Encryptはアカウント/ホスト名単位の制限がある。具体値は実装前に公式ドキュメントで再確認する）
- プラットフォーム自身のドメイン（Console/API、`apps`ドメイン）の請求

## Decision

### 1. 所有権はDNSのTXTレコードで証明する

- `CreateCustomDomain`時に、ドメインごとのランダムなトークン（256bit、base32）を発行する
- 利用者は`_minerva-challenge.<hostname>`に`minerva-verification=<token>`のTXTレコードを置く
- DNS制御を持つ者だけがTXTを置けるので、これが所有権の証明になる。トークンはdomain_idごとに固有で、使い回さない

### 2. ルーティング先の確認（TXTとは別の条件）

ホスト名をAレコード（またはCNAME経由）で解決した結果のアドレス集合が、**空でなく**、そのクラスタのappsドメイン内の探針ホスト名（`routing-probe.<PLATFORM_APPS_BASE_DOMAIN>`。ワイルドカードDNSの配下）の解決結果の部分集合であること。CNAMEを経由しても、解決後のアドレスで比較するため同じ規則で通る。サブドメインはCNAME先を`Application.status.hostname`にするよう案内し、apexはAレコード（またはALIAS/ANAME）で案内する。

CAAレコードは検証時に読み、発行者（既定は`letsencrypt.org`）を許可していなければ**警告**を返す（拒否はしない）。

### 3. 実体化の条件と状態遷移

```
PENDING_DNS ──(TXT 一致 かつ ルーティング先一致)──▶ PROVISIONING ──(CRD status Ready)──▶ ACTIVE
     │                                                    │                                  │
     └──(7日間未検証)──▶ EXPIRED                          └──(失敗)──▶ FAILED          DNS_MISCONFIGURED
                                                                                        (定期再検査で不一致、経路は維持)
```

- `CustomDomain` CRD（と`Certificate`）は、**TXTとルーティング先の両方が通ったときにだけ**作る。ACMEの失敗による無駄な試行とレート制限の消費を避ける
- 検証ワーカーは最初の30分は1分間隔、以降は指数バックオフで最大1時間間隔、7日で`EXPIRED`にする。`VerifyCustomDomain`で即時再検査もできる（Projectごとにレート制限）
- `ACTIVE`後も24時間ごとに再検査し、TXTやルーティング先が外れても経路は落とさず`DNS_MISCONFIGURED`の警告にする（一時的なDNS障害での全断を避ける）

### 4. claimの一意性と引き継ぎ

- `custom_domains`の部分一意インデックスは、状態が`PROVISIONING`以降のものだけに掛ける。`PENDING_DNS`のclaimは他者を妨げない（先に誰かが予約して塞ぐことを防ぐ）
- 検証が通った時点で、そのホスト名を別の行が保持していた場合は次の規則で扱う（1トランザクション内）。
  - 既存の保持者の**トークンのTXTも現在DNSに存在する**: ドメイン所有者が両方を置いている状態で、どちらが正か判定できない。**新しい請求を拒否**（`ALREADY_EXISTS`、既存保持者のProjectは明かさない）
  - 既存の保持者のTXTが**存在しない**: DNS制御を失った/外したとみなし、**新しい請求が既存を引き継ぐ**。既存の行は`RELEASED`にし、CRDを削除する。監査イベント（`custom_domain.taken_over`）を両Projectに記録する
- これにより、アプリ削除後に残ったCNAMEを別のテナントが拾っても、そのテナントがTXTを置けない限り成立しない

### 5. 予約・禁止ホスト名

次は`INVALID_ARGUMENT`で拒否する: ワイルドカード（`*`）、IPアドレスのリテラル、公開サフィックスそのもの（Public Suffix List）、`PLATFORM_APPS_BASE_DOMAIN`（クラスタ別サブドメインを含む）配下、`ROUTING_RESERVED_DOMAINS`（Console/API/レジストリ等、設定）に一致するもの/配下、253文字超、ラベル63文字超、`[a-z0-9-]`以外（IDNはpunycodeへ正規化後に検査）。この検査はTraefikの`Host(`...`)`ルールへ値を埋め込む前のインジェクション対策も兼ねる。

## Alternatives Considered

### Alternative 1: CNAMEがappsドメインを指すことだけで所有権とみなす
- **Pros**: 利用者の手間が1レコードで済む
- **Cons**: 放置されたCNAMEを拾って第三者が請求できる（subdomain takeover）。DNSの制御を証明していない
- **Why not**: 乗っ取りが成立する

### Alternative 2: 請求した者が先取りして固定する（先着で恒久的に確保）
- **Pros**: 単純
- **Cons**: 退会・放置したテナントが他人のドメインを塞ぎ続ける。正当な所有者が取り戻す手段が運営への問い合わせしかなくなる
- **Why not**: TXTによる引き継ぎ規則のほうが運用負荷が小さい

### Alternative 3: ワイルドカード/ドメイン単位ではなくApexの所有者に委任する検証
- **Pros**: 大量のサブドメインを一括で扱える
- **Cons**: 委任モデル・ゾーン管理の概念が増える
- **Why not**: v1はホスト名単位の請求のみ（ワイルドカードのカスタムドメインはスコープ外）

## Consequences

### Positive
- 乗っ取りとなりすましを、DNSの制御を持つ者に限定できる
- 検証前にACMEを呼ばないので、レート制限の浪費を避けられる

### Negative
- 利用者はTXTと、ルーティング先（CNAME/A）の2種類のDNS設定が要る
- 検証用のDNS問い合わせの運用（リゾルバ設定、タイムアウト、キャッシュ）が増える

### Risks
- DNSキャッシュ・伝播遅延で「設定したのに通らない」問い合わせが増える。UIに設定すべき値と、最後の検査結果（何が未達か）を表示する
- Cloudflare等のプロキシ型DNS（オレンジクラウド）はアドレスが一致せず、ルーティング先検査が通らない。v1は非対応とし、設計書に制限として明記する

## Related

- [routing-service-design.md](../design/routing-service-design.md)
- [ADR-0103](0103-routing-service-claims-in-postgres-realization-via-customdomain-crd.md)、[ADR-0105](0105-custom-domain-tls-per-domain-cert-manager-http01.md)
- [ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md) 5.（既定ホスト名は常に有効なまま残す）

## 追記（2026-11-26）: 複数のワークロードクラスタを持つ検証環境

routing-adminが持つappsドメインは全体で1つで、クラスタごとの探針は引けない。検証環境（OCIで確認、現在はVultr。`deploy/infra/vultr/`、テナントの名前は`<id>.apps.<domain>`）では、`routing-probe.apps.<domain>`に全ワークロードノードのAレコードを置く。このため、次の2点はDecision 2を満たさない。

- 対象とは別のクラスタを指すサブドメインも、ルーティング先の確認を通る
- apexには全ノードのアドレスを案内するので、そのまま使えない。検証はサブドメインに限る

本番で複数のワークロードクラスタを使う前に、routing-adminが対象のクラスタの探針を引くように直す。
