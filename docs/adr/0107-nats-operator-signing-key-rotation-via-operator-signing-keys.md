# ADR-0107: NATSのオペレーター鍵はID鍵と署名鍵に分け、署名鍵をローテーションしてID鍵は`pubsub-admin`に渡さない

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0106](0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md)のDecision 7は、Operator鍵を`Signer`の背後（K8s Secret）に置くとしただけで、ローテーションの機構を持たない。現状は1本のオペレーター鍵が、Tenant NATSの信頼点（operator JWTの発行者）とAccount JWT・Account削除要求の署名を兼ねている。この鍵は`pubsub-admin`が常時読めるため、漏えい時に信頼点ごと差し替えるしかなく、その場合は全Account JWTの再署名とNATSサーバー設定の総入れ替えになる。

NATSのoperator modeには、operator JWTに**署名鍵（signing keys）**を載せ、Account JWTをその鍵で署名できる仕組みがある。2026-10-12に埋め込みnats-server（2.15.0、`DirAccResolver`＋`allow_delete`）で、署名鍵で署名したAccount JWTの`$SYS.REQ.CLAIMS.UPDATE`とAccount削除要求の`$SYS.REQ.CLAIMS.DELETE`の両方が受理されることを確認した。

## Decision

1. **鍵を2種類に分ける**:
   - **ID鍵**: operator JWTの発行者。サーバーが信頼する唯一の根で、ローテーションしない。operator JWTと、`resolver_preload`するsystem Account JWTの署名にだけ使う。ブートストラップとローテーションの操作（人間のOperatorの権限）でだけ読み、`pubsub-admin`には読ませない。
   - **署名鍵**: operator JWTの`signing_keys`に載せる。Account JWTとAccount削除要求の署名に使い、`pubsub-admin`が`PUBSUB_ADMIN_OPERATOR_KEY_REF`で参照する。ローテーション対象。
2. **ローテーションの手順**（無停止、ユーザー向け認証情報への影響なし）:
   1. 新しい署名鍵を作り、operator JWTの`signing_keys`を「旧＋新」にしてID鍵で署名し直す。nats-tenantを再起動して反映する（operator JWTはSecretをincludeしているため）。
   2. `pubsub-admin`の署名鍵参照を新しい鍵に切り替えて再起動する。収束ループはACTIVEなAccountも`Resync`ごとにAccount JWTを入れ直すので、全Accountが新しい鍵で再署名される。
   3. Postgresの`pubsub_accounts.signed_by`（最後にpushしたAccount JWTの発行者）が全て新しい鍵になったことを確かめてから、operator JWTから旧鍵を外し、nats-tenantを再起動し、旧鍵のSecretを消す。
3. **Account signing key（ユーザーJWTの署名鍵）は対象外**: Projectごとの鍵であり、発行済みuser JWTの検証に使われる。ローテーションはAccountの再作成に等しいため扱わない。
4. **`signed_by`列**: `pubsub_accounts`に、最後に成功したpushの署名鍵の公開鍵を記録する。手順3の完了判定にだけ使う。
5. **ID鍵の保管**: 署名鍵とは別のSecretに置く。`pubsub-admin`のRole（Secretのget/create/deleteを名前空間内で持つ）が読める名前空間には置かない運用とし、`pubsub-dev-nats`のフラグで保管先を分ける。
6. **ID鍵の漏えい**は本ADRでは扱わない（根の差し替えであり、Account再構築の手順になる。RUNBOOKに既にある再構築手順に従う）。

## Alternatives Considered

### Alternative 1: 鍵を分けず、1本のオペレーター鍵を入れ替える
- **Pros**: 機構が要らない
- **Cons**: 信頼点を変えるため、全サーバーの設定とresolverの全Account JWTを同時に入れ替える必要があり、無停止にならない
- **Why not**: ローテーションの目的（漏えい時に影響を絞る）に合わない

### Alternative 2: 鍵の保管をKMSに移して、鍵自体は回さない
- **Pros**: 鍵が外に出ない
- **Cons**: KMSサービスが未存在（ADR-0106 Decision 7は将来の差し替え先としている）。署名鍵のローテーションが要らなくなるわけではない
- **Why not**: 今は手段が無い。`Signer`の背後なので、後から足しても本ADRの手順は変わらない

## Consequences

### Positive
- `pubsub-admin`の侵害でID鍵（信頼点）は奪われない。署名鍵の漏えいは、ローテーションとID鍵による旧鍵の除去で収束できる
- ユーザーに発行済みのJWTは、ローテーション中も有効なまま
- 追加の常駐処理は無い（既存の`Resync`が再署名を担う）

### Negative
- 手順中にnats-tenantのローリング再起動が2回必要
- 旧鍵を外す前に`signed_by`を確かめる運用手順が必要（外し忘れは害が無いが、早すぎるとAccount JWTの検証が失敗する）

### Risks
- 手順3を早く行うと、旧鍵で署名されたままのAccount JWTがサーバー再起動後に拒否される。RUNBOOKに確認用のSQLを載せる
- 再署名の完了は`Resync`間隔に依存する（既定値はコードを参照）。即時に済ませたい場合は`pubsub-admin`の再起動後に待つ

## Related

- [ADR-0106](0106-pubsub-service-postgres-claims-nats-account-per-project-and-scoped-user-jwt.md): Decision 7（署名鍵の保管）を具体化する
- [ADR-0046](0046-tenant-pubsub-hybrid-exposure.md)
