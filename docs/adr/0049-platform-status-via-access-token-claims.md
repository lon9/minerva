# ADR-0049: プラットフォームレベルの地位（Operator・信頼済みSA）はaccess tokenのclaimで伝え、下流は共通の`Caller`型で判定する

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0022](0022-iam-platform-admin-network-boundary.md)・[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)・[ADR-0024](0024-extend-operator-guard-to-catalog-bootstrap-rpcs.md)・[ADR-0025](0025-trusted-system-service-role-binding-registry.md)・[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)のガードの**実装方式**（各ADRの決定そのものは変えない）

## Context

Platform Operatorであること（`IsOperator`）と、信頼済みシステムサービスであること（`IsTrustedSystemService`、ADR-0025）は、いずれもIAMのRBACとは別の、プラットフォームレベルの地位である（[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)）。現状、この2つはリクエストごとにIAM AuthzへgRPCで問い合わせている。

- 問い合わせ経路は3層で支えられている: Node Agent（L1キャッシュ）、Valkey（L2の`principalFlagCache`。Grant/Revokeで無効化）、Postgres。呼び出し側は`opguard`、`services/iam/admin/connect_platform_admin.go`、Node Agentのハンドラ、IAM AuthzのgRPCサーバーに分かれる
- 呼び出し元の識別（ForwardAuthのヘッダー解析）は、`services/iam/admin/connect_server.go`、`services/project/connect_server.go`、`pkg/opguard/opguard.go`の3か所に**同じ処理が重複**している
- 監査ログのingest（[ADR-0050](0050-audit-log-ingest-authn-authz.md)）は、記録がIAMの可用性に依存しないことを要件とする（ADR-0048）。リクエストごとのIAM問い合わせは、この要件と合わない
- [iam-service-design.md](../design/iam-service-design.md) 3章は「JWTにはidentityのみを載せ、認可は常に`CheckPermission`へ都度問い合わせる」と定めている。理由は、(1)解決済み権限（`permission_key`）を内部表現としてIAM境界の外に漏らさないこと、(2)RoleBindingの変更後もトークンが失効するまで古い権限が有効になり続ける陳腐化を避けること。これはテナントのRBACの話であり、Operator・信頼済みSAには当てはまらない
- 使用リソースを最小化する方針（2026-09-09）がある。3層のキャッシュと問い合わせRPCは、この2つのフラグのためだけに維持されている

## Decision

**Operatorと信頼済みSAの地位を、access tokenのclaimとして発行時に載せ、検証側はローカルで判定する。** 下流は、ヘッダーとトークンのどちらからでも同じ`Caller`型を得て、共通のガードで判定する。

1. **原則のスコープを明確化する**: 「認可は常に`CheckPermission`」は、**テナントのRBAC**（`permission_key`によるProject単位の認可）に限る。Operator・信頼済みSAはRBACではなくプラットフォームレベルの地位で、claimで伝えてよい。iam-service-design.md 3章にこの旨を追記する
2. **claim**: Hydraのtoken hook（`services/iam/admin/hydralogin`）が、既存の`principal_type`/`principal_id`と同じ`ext`配下に、次を発行時に載せる。値が真のときだけ載せ、載っていなければ偽として扱う（fail-closed）
   - `is_operator`: `principal_type=user`で、`platform_operators`に登録済みのとき
   - `trusted_system_service`: `principal_type=service_account`で、`trusted_system_services`に登録済みのとき
   - `service_name`: 信頼済みSAのとき、レジストリの`service_name`。**`service_name`単独では信頼しない**（テナントが同名のSAを作れるため）。必ず`trusted_system_service`とセットで解釈する。レジストリへの登録はOperatorのみが行える（ADR-0025）
3. **検証の共通化**: `pkg/tokenverify`の`Verify`が、principalに加えて上記フラグを返す。JWT検証ロジックを持つのは、ForwardAuth、およびTraefikを経由しないサービス（ADR-0050のaudit-writer、mcp-adapter）に限る
4. **ForwardAuthのヘッダー転送**: ForwardAuthは、フラグを`X-Minerva-Principal-Operator`・`X-Minerva-Principal-Trusted-System-Service`・`X-Minerva-Principal-Service-Name`として転送する。Traefikがクライアント送信の同名ヘッダーを除去する一覧（[middlewares.yml](../../deploy/helm/traefik/dynamic/middlewares.yml)）にも同じ名前を加え、[middlewares_test.go](../../deploy/helm/traefik/dynamic/middlewares_test.go)で担保する。これを欠くとヘッダー偽装で昇格できる
5. **`Caller`型とガードの共通化**: 呼び出し元の識別（`principal`＋フラグ）を1つの型にまとめ、ヘッダーからもトークンからも同じ型で得られる共通パッケージを設ける。`RequireOperator`・`RequireTrustedSystemService`は`Caller`だけを見る。上記の3か所のヘッダー解析を、これに置き換える
6. **失効のタイミング**: フラグの付与・剥奪は、次のトークン発行時に反映される。access tokenのTTLは10分（[hydra.yml](../../deploy/dev/compose/hydra/hydra.yml)）なので、剥奪後の最大の露出窓は約10分。refresh tokenのTTL（24時間）の間に、refreshでtoken hookが再実行され、claimが再評価されることを**実装前にe2eで確認する**（Risks参照）
7. **段階的な移行**:
   - **ステップ1**: claim付与、`tokenverify`、ForwardAuthのヘッダー転送、`Caller`型と共通ガード、既存ガードの置き換え。既存のIAM RPCとキャッシュは残す
   - **ステップ2**: 呼び出し元がなくなったことを確認してから、IAM Authzの`IsOperator`/`IsTrustedSystemService`RPC、Node Agentのハンドラ、`principalFlagCache`（L2）とそのinvalidatorを削除する。protoのbreaking changeなので`buf breaking`で確認する

## Alternatives Considered

### Alternative 1: 現状維持（リクエストごとにIAMへ問い合わせる）
- **Pros**: 剥奪が即時に反映される。既存の3層キャッシュがそのまま使える
- **Cons**: 監査ログのingestがIAMの可用性に依存する。ヘッダー解析の重複が残る。2つのフラグのために3層のキャッシュと2つのRPCを維持し続ける
- **Why not**: 剥奪の遅れ（約10分）は、既存の設計がすでに許容している露出窓（ユーザー停止、`client_secret`漏洩）と同じ水準で、即時性の利点が維持コストに見合わない

### Alternative 2: 信頼済みSAだけclaimにし、`IsOperator`は都度問い合わせを維持する
- **Pros**: 最高権限である人間のOperatorの剥奪が即時に効く
- **Cons**: 2つの機構が並存し、共通化が中途半端になる。Operatorのキャッシュ・RPCも残る
- **Why not**: Operatorの剥奪も、ユーザー停止と同じ露出窓に収まる。一貫性を優先する。refresh時にtoken hookが再実行されない場合は、この判断を見直す（Risks）

### Alternative 3: mTLSのピア識別（SPIFFE/SPIRE等）
- **Pros**: 通信路レベルで識別できる。トークンの盗用に強い
- **Cons**: サービスメッシュ・CA基盤の要否が未決（control-plane-architecture.md 10章）。現在のサービス間gRPCはすべて`insecure.NewCredentials()`で、証明書の発行・配布の基盤がない。Operatorはユーザー（トークン経由）なので、ピア識別だけでは足りない
- **Why not**: 決定が前提とする基盤が存在しない。メッシュ導入後にも、claimと併用できる

### Alternative 4: 解決済み権限（`permission_key`）までトークンに載せる
- **Pros**: `CheckPermission`の問い合わせ自体が不要になる
- **Cons**: 内部表現がIAM境界の外に漏れる。RoleBinding変更後の陳腐化が権限そのものに及ぶ（iam-service-design.md 3章が却下した理由）
- **Why not**: 本ADRの対象はプラットフォームレベルの2つのフラグのみで、テナントのRBACは変えない

## Consequences

### Positive
- Operator・信頼済みSAの判定に、IAMへの問い合わせが要らなくなる。IAM Authzの負荷とホップが減り、ingestのようなTraefikを経由しない経路でも判定できる
- ステップ2で、`IsOperator`/`IsTrustedSystemService`のRPC、Node Agentのハンドラ、L2キャッシュとinvalidatorが削除できる（使用リソースの削減）
- ヘッダー解析の3重複が1つになり、ガードの実装が`Caller`型に統一される

### Negative
- **剥奪と付与の反映がトークン発行時**になる（最大約10分）。Operatorを新たに付与した人は、次のトークン発行（再ログインまたはrefresh）まで反映されない
- token hookが発行のたびにレジストリを引く（`platform_operators`または`trusted_system_services`の1クエリ）。トークン発行は頻度が低い（SAあたり約10分に1回）ため、負荷は小さい見込み
- JWTに認可情報（プラットフォームレベルの地位）を載せることになり、iam-service-design.md 3章の「identityのみ」の適用範囲が変わる（Decision 1）
- ステップ2はprotoのbreaking changeを含む

### Risks
- **refresh時にtoken hookが再実行されない場合**、Operatorを外してもrefresh tokenのTTL（24時間）の間、旧claimが残る。実装前に、実際のHydraで、refresh grantでもtoken hookが呼ばれclaimが再評価されることをe2eで確認する。確認できなければ、Operatorだけ都度問い合わせを維持する（Alternative 2）
- **ブートストラップの順序**: `IAM_ADMIN_BOOTSTRAP_OPERATOR_EMAIL`によるログイン時の自動登録（iam-service-design.md 10.4章）が、初回のトークン発行より前に完了する順序を、テストで固定する。順序が逆だと、最初のログインでOperatorとして扱われない
- **ヘッダーの除去漏れ**: Decision 4のとおり、転送するヘッダーを増やすたびに、除去一覧とテストの更新が必要になる
- **hook障害時の挙動**: レジストリの引き込みに失敗した場合は、claimを載せずに発行するのではなく、トークン発行自体を失敗させる（fail-closed。既存の`resolvePrincipal`のエラー処理と同じ）

## Implementation status

- **ステップ1（実装済み）**: token hookのclaim発行、`tokenverify.VerifyIdentity`、ForwardAuthのヘッダー転送とTraefikの除去一覧、`pkg/caller`と既存ガードの置き換え（`pkg/opguard`は廃止）。実装前の確認事項（Risks）はすべて実Hydraのe2eで検証済み: refresh grantでtoken hookが再実行される、ブートストラップOperatorの初回トークンから`is_operator`が載る、フックの失敗でトークン発行が失敗する
- **ステップ2（実装済み、2026-09-21）**: `IamAuthzService`の`IsOperator`/`IsTrustedSystemService`のRPC、Node Agentのハンドラ、`authz.Service`の対応メソッドと`trustedSystemServices`/`operators`の依存、`principalFlagCache`（L2）とそのinvalidatorを削除した。`buf breaking`の指摘は、この削除（RPC 2つ・メッセージ4つ）のみ。リポジトリ層の`IsTrusted`も削除した。旧バージョンとの後方互換性は考慮しない（ユーザー判断）ので、ロールアウト順序の制約は置かない。Valkeyには`principal_flag:*`のキーが残るが、読み書きするコードはなく無害（掃除の手順はRUNBOOK）

## Related

- [ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md): Operator権限をテナントRBACから分離する決定。本ADRの前提
- [ADR-0025](0025-trusted-system-service-role-binding-registry.md): 信頼済みSAレジストリ。`CreateTrustedRoleBinding`のガードも、本ADRのclaimによる判定に置き換わる
- [ADR-0050](0050-audit-log-ingest-authn-authz.md): 本ADRのclaimを使う最初の利用者（audit-writerのingest）
- [iam-service-design.md](../design/iam-service-design.md) 3章: 「JWTにはidentityのみ」の原則。本ADRでスコープを明確化する
- 実装: [platform-status-claims-implementation-todo.md](../todo/platform-status-claims-implementation-todo.md)
