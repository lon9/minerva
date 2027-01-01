# ADR-0067: ExchangeWorkloadIdentityTokenが返すaccess tokenはHydraのRFC 7523 JWT Bearer grant経由で発行する

**Date**: 2026-09-28
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)は、`ExchangeWorkloadIdentityToken`が返すMinerva access tokenの発行者をRisksとして未確定のまま残し、「HydraのJWT Bearer grant（RFC 7523、trust relationship）でK8s APIサーバーの発行者を信頼させる案を第一候補として実装前に検証する」としていた。IAMが独自にトークンを署名すると、Gateway・各サービスの検証経路がHydra公開鍵とIAM公開鍵の2つに増え、[ADR-0006](0006-hydra-jwt-access-token-strategy.md)で確立した「access tokenはHydraが発行するJWT」という前提が崩れる。

調査の結果、Ory HydraはRFC 7523のJWT Bearer grant（`urn:ietf:params:oauth:grant-type:jwt-bearer`）をネイティブサポートしており、`Trust OAuth2 JWT Bearer Grant Type Issuer`という管理APIで外部issuerとの信頼関係（issuer/subject/対象クライアント）を事前登録できることを確認した。

## Decision

**IAM Serviceの`ExchangeWorkloadIdentityToken`は、Hydraに対しK8s APIサーバーの発行者との信頼関係を事前登録しておき、RFC 7523のJWT Bearer grantでHydraからaccess tokenを取得して返す。IAM自身はトークンを署名しない。**

1. 受け取ったProjected ServiceAccountToken（issuer=K8s APIサーバーのservice account issuer URL）を、まずIAM Service自身がissuer/subject/audienceについて検証し、対応する`WorkloadIdentityBinding`（[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）を引く
2. `WorkloadIdentityBinding`の作成時、IAM Adminは対応するissuer/subjectの組み合わせについて、Hydraの`Trust OAuth2 JWT Bearer Grant Type Issuer`APIでtrust relationshipを事前登録する（バインディングのCRUDと1:1で連動させる）
3. IAM Adminはconfidential clientとして、検証済みのProjected ServiceAccountTokenをassertionに使い、Hydraへ`grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer`のトークンリクエストを送り、紐付け先ServiceAccountとしてのaccess tokenを取得して呼び出し元へ返す
4. これにより発行者は常にHydraのままになり、Gateway・各サービスの`pkg/tokenverify`検証経路は変更不要

## Alternatives Considered

### Alternative 1: IAMが独自にJWTを署名して発行する
- **Pros**: Hydraとの追加連携が不要で実装が単純に見える
- **Cons**: Gateway・各サービスがHydra公開鍵とIAM公開鍵の2つの発行者を検証する必要が生じ、[ADR-0006](0006-hydra-jwt-access-token-strategy.md)の前提（access tokenはHydraのJWT）が崩れる。`pkg/tokenverify`・Gatewayの検証ロジックへの変更が全サービスに波及する
- **Why not**: 検証経路を1つに保つことを優先する

### Alternative 2: HydraのIntrospection APIを拡張し、Hydra以外が発行したトークンも検証可能にする
- **Pros**: トークン形式の変更なしで済むように見える
- **Cons**: Hydraは自身が発行していないトークンをintrospectionできない。これを可能にするにはHydra自体への非標準の改造が必要になり、アップストリームの更新に追従できなくなる
- **Why not**: 標準外の改造は避ける

## Consequences

### Positive
- access tokenの発行者は常にHydraのまま保たれ、Gateway・全サービスの既存検証経路（[ADR-0006](0006-hydra-jwt-access-token-strategy.md)）を変更せずに済む
- IAMが新しい署名鍵・鍵管理を持つ必要がない

### Negative
- `WorkloadIdentityBinding`の作成・削除のたびに、Hydra側のtrust relationship登録・削除を連動させる実装が必要になる（バインディングとHydra設定という2箇所の整合性を保つ必要がある）

### Risks
- trust relationshipの`subject`マッチングを誤ると、意図しないServiceAccountとしてトークンが交換されてしまう。issuer/subject/audienceの検証ロジックは[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)で既に明記した通りTDDで網羅する
- `WorkloadIdentityBinding`とHydra trust relationshipの整合性が崩れた場合（片方だけ削除される等）の検知手段は実装時に決める

### Addendum (2026-09-30): 署名鍵ローテーションへの追従とissuerの扱い

- **鍵ローテーション**: Hydraは1 grant = 1 JWKのため、K8sの署名鍵が変わるとtrustが古くなる。IAM Adminが定期ジョブでK8s JWKSを取得し、登録済みtrustと差分があれば再登録する（新しい鍵のgrantを追加し、JWKSから消えた鍵のgrantを削除）。全鍵ぶんのgrantを登録するのではなく、差分同期とする（省リソース方針、実装が小さい）。
- **issuer**: v1は単一issuerのみサポートする。Hydra token hookのペイロードにissuerが含まれないため、複数issuerで同一subjectを束縛することはできない。マルチクラスタ対応が必要になった時点で別ADRで再検討する。

## Related

- [ADR-0006](0006-hydra-jwt-access-token-strategy.md): access token戦略の前提
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md): 本ADRが解決する未確定事項の出所
