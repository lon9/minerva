# ADR-0054: Notificationは4つのscope（PRINCIPAL/PROJECT/GLOBAL/OPERATOR）を持ち、PROJECT/OPERATORは通知専用permission_keyでfan-outし、既読は統一テーブルで管理する。リアルタイム配送はPostgres LISTEN/NOTIFYを使う

**Date**: 2026-09-23
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Notification Service（[notification-service-design.md](../design/notification-service-design.md)）は、内部イベントをテナント/Platform Operatorへ配信する。設計の過程で以下を決める必要があった。

1. 通知の宛先をどう表現するか（個人宛、Project宛、全体宛、Operator宛の区別）
2. Project宛の通知を、Projectの誰に配るか。単純に「RoleBindingを持つ全員」にすると、RoleBindingはGroup（`PRINCIPAL_TYPE_GROUP`）にも紐づくため、Groupという実体のない宛先に配信しようとして壊れる。また、Projectの閲覧権限を持たない人にまで通知が届くのは望ましくない
3. 既読状態をどう管理するか。宛先ごとにfan-out行を先に作る設計だと、全ユーザー宛（GLOBAL）の通知で行数が利用者数に比例して膨張する
4. Web Console/CLIへのリアルタイム配送を、複数レプリカを跨いでどう実現するか。既存の共有Valkey（L2キャッシュ、[ADR-0032](0032-redis-to-valkey-migration.md)）に相乗りする案と、Postgres `LISTEN`/`NOTIFY`を使う案があった

## Decision

### 1. scopeを4種類とする

`PRINCIPAL`（特定の1 principal宛）、`PROJECT`（Projectの実効通知権限保持者宛）、`GLOBAL`（全テナントユーザー宛）、`OPERATOR`（全Platform Operator宛）。

### 2. PROJECT scopeは、通知専用permission_keyでfan-outする

RoleBindingの`principal`をそのまま宛先にしない。次のアルゴリズムで解決する。

```
1. candidates = IamAdminService.ListRoleBindings(project_id) の principal 一覧
   - USER/SERVICE_ACCOUNT はそのまま候補に追加
   - GROUP は IamAdminService.ListGroupMembers(group_id) で展開してから候補に追加（再帰的に）
2. pkg/authz で CheckPermissions(project_id, candidates, "<source_service>.notifications.receive")
   をバッチ呼び出しし、true が返った principal だけを notification_recipients へfan-outする
```

`<source_service>.notifications.receive`は、その通知の発行元サービスが本来持つ業務パーミッション（`build.view`等）とは**別に新設する専用permission_key**であり、`tier=reader`で登録する（[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)）。理由:

- 「Projectを閲覧できる権限」と「通知を受け取る権限」は別の関心事であり、混同すると片方だけを外す（アクセスはできるが通知はいらない、等）という自然な要求を表現できなくなる
- `tier=reader`で登録すれば、基本ロール（Scout/Tactician/Strategos）の権限集合に自動的に組み込まれ、追加の初期設定なしに「Projectに何らかの形でアクセスできる人は通知も受け取る」という妥当な初期状態になる
- ビットマスクRBAC・Group階層の実効権限計算は再実装せず、既存の`CheckPermission`/`CheckPermissions`（IAM Authz、L1/L2キャッシュ経由）にそのまま委譲する

**負荷面の検討**: 通知専用permission_keyをサービス単位で新設しても、L2（Valkey）はprincipal単位で実効権限ビットマスク全体をキャッシュするため、permission_key数が増えてもキャッシュキー数・ヒット率には影響しない。L1（Node Agent、`(project_id, principal_type, principal_id, permission_key) → bool`）はpermission_key単位でキーが増えるが、既存のTTL 5秒・LRU上限10万エントリ（[ADR-0011](0011-two-tier-cache-invalidation.md)）の範囲内に収まると判断した。

### 3. OPERATOR scopeは`platform_operators`（user_idのみ）を対象とする

`IamPlatformAdminService.ListOperators()`が返す`user_ids`全員に配信する。ServiceAccountをOperatorにする仕組みは現状存在しない（`platform_operators`は`user_id`のみをキーにする、[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)）ため、OPERATOR scopeの受信者は人間のOperatorユーザーに限定する。自動化用SA対応が必要になった場合はIAM側の別ADRとする。

### 4. 既読管理は全scope共通の`notification_reads`テーブル1本とする

宛先ごとに「未読」行を先回りして作らず、**既読になった時だけ**`notification_reads(recipient_id, notification_event_id, read_at)`へ行を作る。未読判定は`notification_events`からのLEFT JOINで表現する（[notification-service-design.md](../design/notification-service-design.md) 5章のクエリ）。GLOBAL scopeは`notification_recipients`へのfan-outを行わず、無条件マッチとして扱うため、全ユーザー分の行が発生しない。

`notification_recipients`（fan-out用の宛先解決結果）は、宛先の解決にIAM側の状態（RoleBinding/Group/Operator登録）の参照が必要なPROJECT/OPERATOR scopeにのみ書き込む。PRINCIPAL/GLOBALはイベント自体に宛先が自明なため、fan-out行を作らない。

### 5. リアルタイム配送はPostgres LISTEN/NOTIFYを使う

```
notification-worker: INSERT ... ; NOTIFY notification_events, '<recipient_id>'
  （INSERTと同一トランザクション内でNOTIFYし、book-keepingとの原子性を保証する）
notification-admin（各レプリカ）: LISTEN notification_events
  → 該当recipient_idのローカルWatchNotificationsストリームへ即座に転送
```

Valkeyのpub/subは使わない。本リポジトリはPgBouncer等の外部プーラーを使わず`pgxpool`のクライアント側プールのみのため、LISTEN専用のセッション接続を確保する上での障害がない。

## Alternatives Considered

### Alternative 1: RoleBinding保持者全員に配信する（permissionでフィルタしない）
- **Pros**: 実装が単純
- **Cons**: RoleBindingはGroupにも紐づくため、Groupという宛先不能な対象への配信を試みることになる（バグ）。また、限定的な閲覧権限のロールにまで通知が届き、意図しない情報の露出になりうる
- **Why not**: 正しく動かない（Group）ことと、最小権限の原則に反すること

### Alternative 2: 発行元の業務パーミッション（例: `build.view`）でフィルタする
- **Pros**: 新しいpermission_keyを増やさずに済む
- **Cons**: 「閲覧できる」と「通知してほしい」を混同する。カスタムロールで独立に制御できなくなる
- **Why not**: 関心事の分離を優先した

### Alternative 3: GLOBAL scopeもPROJECT/OPERATORと同じくfan-out行を作る
- **Pros**: 既読判定のクエリが単純な等値結合になる
- **Cons**: 全ユーザー分の行が毎回発生し、ユーザー数に比例して肥大化する
- **Why not**: スケールしない。無条件マッチのクエリ分岐で十分表現できる

### Alternative 4: リアルタイム配送に共有Valkey（既存L2キャッシュインスタンス）のpub/subを使う
- **Pros**: 既に運用中の共有インスタンスを流用でき、新規コンポーネントが増えない
- **Cons**: IAM Authzの実効権限L2キャッシュ（レイテンシクリティカルなホットパス）と同じインスタンスに相乗りすることになり、通知量の急増がnoisy neighborとしてIAM Authzに干渉するリスクがある。commit後の別途PUBLISHが必要になり、INSERTとの原子性が保証されない（two-write問題）
- **Why not**: 原子性（NOTIFYはINSERTと同一トランザクションで発行できる）と、既存ホットパスへの影響回避を優先した

## Consequences

### Positive
- アクセス権と通知権を独立に構成できる（カスタムロールで通知だけを外す/追加する）
- Group経由のRoleBindingを正しく展開してから通知するため、宛先不能な対象への配信バグを構造的に防げる
- 既読テーブルの統一により、scopeごとに異なる既読管理ロジックを持たずに済む
- リアルタイム配送がbook-keepingと同一トランザクションで完結し、二重書き込みの不整合を持ち込まない

### Negative
- PROJECT scopeのfan-out時に、`IamAdminService`（低頻度・書き込み中心のプロセス）へRoleBinding/Group一覧取得の呼び出しが発生する。イベント頻度が上がった場合の負荷は未検証
- Postgres NOTIFYは未接続時に届かない（fire-and-forget）。表示の遅延はあり得るが、正本である`notification_events`テーブルへの`ListNotifications`で埋め合わせる
- 各送信元サービスは、通知を出すたびに専用permission_keyの新設・カタログ登録という追加の一手間が必要になる

### Risks
- `notification-admin`のレプリカ数が増えた場合のPostgres LISTENコネクション数のスケール上限は未検証（実装時に確認する）
- PROJECT scopeのCheckPermissionsバッチのサイズ（1 Projectの候補者数）が非常に大きい場合のレイテンシは未検証

## Related

- [ADR-0053](0053-notification-ingest-without-broker.md): イベントの記録経路（本ADRは記録後の受信者解決・配信を扱う）
- [ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md): permission tierと基本ロールへの自動反映
- [ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md): `platform_operators`がuser_idのみをキーにする前提
- [ADR-0011](0011-two-tier-cache-invalidation.md): L1/L2キャッシュの構造。負荷検討の根拠
- [ADR-0032](0032-redis-to-valkey-migration.md): 検討したが不採用にした共有Valkeyインスタンス
- [notification-service-design.md](../design/notification-service-design.md) 4〜6章
