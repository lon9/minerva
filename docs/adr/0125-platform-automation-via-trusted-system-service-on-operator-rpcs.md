# ADR-0125: Operator専用RPCの大半は信頼済みシステムサービスにも開き、プラットフォーム運用の自動化にSDK（client credentials）を使えるようにする

**Date**: 2026-10-24
**Status**: accepted
**Amends**: [ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)（Operator専用RPCのガード対象）
**Deciders**: lon9, Claude

## Context

[ADR-0027](0027-separate-operator-cli-sdk-and-retire-bootstrap-cli-flags.md)でOperator向けSDK（`sdk/go/operator`・`platformadmin`ほか）を用意し、`sdk/go/auth`はclient credentialsとworkload identityを備えている。ところがOperator専用RPCのガード`RequireOperator`は`IsOperator && Principal.Type == PrincipalUser`を要求する。OperatorはDBの`platform_operators`に載った**人間のユーザー**に限られ、ServiceAccountはOperatorになれない。このため、CI/CDやバッチでプラットフォーム運用（カタログ登録、削除タスクの再実行、使用量の取得など）を自動化しようとすると、ブラウザを開ける人間のトークンをCIに置くしかなかった。人間の資格情報をCIに置くことは監査上も運用上も避けたい。

信頼済みシステムサービス（[ADR-0025](0025-trusted-system-service-role-binding-registry.md)）は、Operatorが登録したServiceAccountで、`trusted_system_service` claimを持つ（[ADR-0049](0049-platform-status-via-access-token-claims.md)）。client credentialsで認証でき、`Operator または trusted`を許すRPCは既に存在する（`ListOperators`、Routingの全RPCなど）。

## Decision

1. Operator専用だったRPCのうち、次の**除外**を除くものを`RequireOperatorOrTrustedSystemService`に変える。人間のOperatorは従来どおり通る。自動化は、信頼済みとして登録した専用ServiceAccountでSDKのclient credentialsを使って行う。
   - 対象サービスと主なRPC: IAM（カタログ登録・`SeedIAMPermissions`・内部ServiceAccount作成と一覧・全ユーザー一覧・IdP管理・アクセス申請の横断一覧・信頼済みサービス一覧）、Project（`EnableCoreServicesForInternalProject`・削除状況の参照・削除タスクのretry/skip）、Audit（プラットフォーム監査イベントの参照）、Notification（`SendNotification`・`ListNotifications`・`WatchNotifications`・`MarkAsRead`）、Application（`ListOrphanedResources`）、Database（`ListDatabasesAcrossProjects`・`ForceStopDatabase`）、Metering（4RPCすべて）。
2. **人間のOperatorに限定したままにする**もの。
   - **ID・信頼の変更**: `GrantOperator`、`RevokeOperator`、`RegisterTrustedSystemService`、`RevokeTrustedSystemService`、`RotateServiceAccountSecret`。自動化用ServiceAccount自身の権限や資格情報を変える操作を、そのServiceAccountに許さないため。
   - **Operator個人に紐づくもの**: `CreateAccessRequest`、`WithdrawAccessRequest`（申請者本人の概念で、`platform_operators`とのJOINで成立する）。ServiceAccountが作ると、`ListAccessRequests`に出ない孤立した行になる。
   - なお、Notificationの`ListNotifications`・`WatchNotifications`・`MarkAsRead`は呼び出し元自身の通知箱を扱うが、通知はprincipal_idだけで引き、配信（fan-out）もServiceAccountを宛先に含める（PROJECTスコープはRoleBindingを持つSA、PRINCIPALスコープは指定したSA）ため、信頼済みシステムサービスにも開く。
3. **呼び出し元のサービス名による絞り込みは行わない。** `trusted_system_service`は引き続き真偽値のみで判定する。許可リストの管理コストに見合わないと判断した（2026-09-25に、platform RPCの信頼済みSA分離を見送った判断と同じ理由）。
4. 監査ログの actor は呼び出し元から決める。Operatorなら`operator`、ServiceAccountなら`service_account`とし、`ActorOperator`を固定で書いている箇所（Projectの削除タスク操作、Meteringのエクスポート）は判別に直す。自動化された操作が人間のOperatorの操作として記録されないようにする。
5. `pkg/caller`に`RequireOperatorOrTrustedSystemServiceFromHeaders`を追加し、`RequireOperatorFromHeaders`と対にする。

## Alternatives Considered

### Alternative 1: ServiceAccountもOperatorにできるようにする
- **Pros**: 既存のOperator専用RPCがすべてそのまま使える
- **Cons**: `platform_operators`は`users`を参照する人間の台帳で、`GrantOperator`の前提（既存Operatorのみが任命）も人間を想定している。ServiceAccountを混ぜると、Operatorの意味とOperator Consoleの一覧が崩れる
- **Why not**: 影響範囲が広く、ADR-0023/0049の前提を変える

### Alternative 2: 自動化用に人間のOperatorのトークンをCIに置く（デバイスフロー）
- **Pros**: コード変更が不要
- **Cons**: 人間の長寿命の資格情報をCIに置く。監査ログ上も人間の操作と区別できない
- **Why not**: 運用・監査の両面で避けたい

### Alternative 3: 呼び出し元のサービス名で許可リストを持つ
- **Pros**: 侵害時の影響範囲を絞れる
- **Cons**: 許可リストの管理が増える。`DescribeCatalog`にRPC単位の宣言を足す案も、ADR-0029/0075の枠組みの拡張が必要で、この変更には大きすぎる
- **Why not**: 利用者の判断で見送り（決定3）。必要になった時点で、影響の大きいRPCだけに数行のガードを足す方が小さい

## Consequences

### Positive
- プラットフォーム運用をCI/CDやバッチから、人間の資格情報なしで自動化できる。
- ID・信頼の変更は人間のOperatorに残るため、自動化用ServiceAccountが自分や他者の権限を広げることはできない。
- 監査ログで人間のOperatorとServiceAccountの操作を区別できる。

### Negative
- 信頼済みシステムサービスのどれか1つが侵害されると、このADRで開いたRPC（`ForceStopDatabase`、`EnableCoreServicesForInternalProject`、IdP管理など）を呼べる。信頼済みの集合は小さく、Operatorだけが登録できるが、サービス名での絞り込みがないため、侵害時の影響範囲は広がる。
- 「Operator専用」と書いてあるルーターのコメントや運用文書に、古い記述が残りうる。

## Amendment (2026-11-14): 呼び出し元の束縛を入れる

アーキテクチャレビュー（CF-05）で、決定3（サービス名による絞り込みを行わない）が実害を持つと分かった。信頼済みサービスの1つが侵害されると、このADRで開いたRPCに加え、`OnProjectDeleted`や`MintGitHubInstallationToken`など信頼済みならだれでも呼べるRPCも呼べる。2026-09-25の「分離は見送り」は、許可リストの実装コストを理由にしていたが、そのコストを払う。利用者が確認した（DES-01）。

- **決定3を覆す。** `pkg/caller`に`ServiceBindingPolicy`と`ServiceBindingInterceptor`を置き、サービスごとに「RPC（procedure）→許可するサービス」の表を1か所に持つ。表に無いRPCは信頼済みサービスから拒否する（既定拒否）。サービスはservice_group、無ければservice_nameで識別する（`Caller.ServiceIdentity`）。Operator・一般ユーザー・未登録のSAはインターセプタを素通りし、ハンドラ自身のガードが決める。Traefikのmiddlewareでは主体ヘッダの値による許可・拒否を書けず、ADR-0002もAuthZを各サービスに委ねているため、`pkg/caller`側に置く。
- **自動化用の識別子 `platform-automation`（service_group）を新設する。** 決定1で開いたRPCには、実際の呼び出し元に加えてこの識別子だけを許可する。運用自動化のSAはOperatorがこのgroupで登録する。これで決定1の目的（CI/CDから人間の資格情報なしで運用する）は保たれ、storageのような他の信頼済みサービスは呼べなくなる。決定2（ID・信頼の変更は人間のOperatorのみ）は変わらず、表ではOperatorOnlyにする。
- 手続き一覧（生成された記述子）と表を双方向に突き合わせるテストで、新しいRPCの分類漏れを落とす。
- 適用範囲: IAMのPlatformAdminServiceを先に入れた（`services/iam/admin/platform_binding.go`）。他のサービスのPlatform RPCは同じ仕組みに順に載せる（IMP-05の残り）。

## References
- 実装: `pkg/caller/caller.go`、`services/{iam/admin,project,audit,notification,application,database,metering}`の各`platform*.go`
- テスト: 各サービスの`*automation_test.go`ほか。IAMは`connect_platform_automation_test.go`
