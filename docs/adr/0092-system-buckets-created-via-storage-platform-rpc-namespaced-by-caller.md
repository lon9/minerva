# ADR-0092: 内部システムバケットは各サービスがStorage PlatformのRPCで作成し、名前空間は呼び出し元のサービス名で決める

**Date**: 2026-10-01
**Status**: accepted
**Deciders**: lon9

## Context

Container Registryのblob、Buildログ、監査ログアーカイブは、テナントの`Bucket` CRDとは別の「内部システムバケット」に置く（[storage-service-design.md](../design/storage-service-design.md)）。バケットの命名・作成方法・資格情報の渡し方は未決で、Storage Serviceが利用側のサービス名や用途を設定に持つ形にすると、サービスが増えるたびにStorage側の変更が要り、密結合になる。一方、Storage Serviceは「レジストリを知らない」一方向依存を維持する方針（設計書）である。

使える既存の仕組み: trusted system serviceのCaller（`ServiceName`は登録済みの名前で、信頼済みフラグとセットでのみ設定される。`service_name`はDBでUNIQUE。ADR-0025・ADR-0049）、通知サービスで確立したplatform RPCパターン（テナントRPCとは別のRPCに`RequireTrustedSystemService`ガード）、`GetStorageCredentials`のSTS＋セッションポリシー（ADR-0066）。

## Decision

1. **用途ごとに別バケットにする。** 権限（zotの資格情報の漏洩で監査アーカイブに届かない）、保持・削除のライフサイクル、障害・容量の影響範囲を用途ごとに分けるため。
2. **各サービスが`StoragePlatformAdminService`のRPCで自分のバケットを作る。** Storage Serviceは利用側のサービス名・用途を一切知らない。
   - `EnsureSystemBucket(purpose)`: 冪等に作成する。作成済みなら何もしない。
   - `GetSystemBucketCredentials(purpose, access[])`: 既存の`SessionPolicy`/`STSIssuer`で、呼び出し元自身のバケットと要求操作（read/write/delete）に絞った一時資格情報を返す。固定のアクセスキーは配らない。
3. **バケット名は呼び出し元から機械的に導出する。** `sys-<名前空間>-<purpose>`。名前空間はCallerの検証済みの`ServiceGroup`、無ければ`ServiceName`（どちらもリクエストのフィールドからは取らない）。ワークロードクラスタごとにSAを分けても（ADR-0097・ADR-0098、`service_name`はUNIQUEなのでクラスタ別SAは`service_group`だけを共有する）バケットは1つのまま保つため、groupを優先する（2026-11-07改訂）。`purpose`は小文字英数字のみ（**ハイフン禁止**）で検証する。最後のハイフンが常にサービス名と用途の区切りになり、異なる(サービス, 用途)の組が同じバケット名にならない（ハイフンを許すと`build`+`logs-x`と`build-logs`+`x`が衝突し、名前空間の分離が破れる）。全体は63文字以内。呼び出し元は自分の`ServiceName`の名前空間のバケットだけを作成・資格情報取得できる。他サービスのバケットには到達できない。
4. **ガードは`RequireTrustedSystemService`＋`ServiceName`が空でないこと。** 認可はCheckPermissionではなく、platform RPCの既存パターン（ADR-0025・通知サービスのPlatformAdminService）に従う。
5. **`Bucket` CRD・Namespace・ResourceQuotaは使わない。** 状態はS3上のバケットの存在のみ。`sys-`プレフィックスはシステム用に予約し、テナントの物理名（`bkt-<UID>`）と衝突しない。`SessionPolicy`の物理名検証は`bkt-<UID>`に加えて`sys-`形式を受け入れるよう拡張し、ワイルドカードやパスは引き続き拒否する。
6. **バケットの削除RPCは作らない。** 中のオブジェクトは各サービスが自分の資格情報で消す（Buildログはfinalizer、レジストリblobはzotのGC、ADR-0083）。バケット自体は恒久。
7. **`EnsureSystemBucket`は`versioning_enabled`（bool）を受け取れる。** 監査ログアーカイブは上書き不可の担保をバージョニングに頼る（ADR-0051・ADR-0065）ため。用途そのものはStorage側が解釈しない汎用のフラグで、有効化のみ・無効化は不可。
8. **S3の管理は`storage-admin`が自身の管理者identity（`STORAGE_ADMIN_STS_*`）で行う。** 新しい環境変数は設けず、STSエンドポイントが未設定ならRPCは`UNAVAILABLE`を返す。監査記録はProject単位のイベントを前提とするため、このplatform RPCでは記録しない（バケットの存在はS3側で確認できる）。
9. **利用側は起動時に`EnsureSystemBucket`を呼ぶが、Storageが落ちていても起動は止めず、使用時にリトライする。**

## Alternatives Considered

### Alternative 1: Storage Serviceが起動時に固定のバケット一覧を作る
- **Pros**: 実装が最小。利用側にRPC呼び出しが要らない。
- **Cons**: Storage側が利用側のサービス名・用途を設定に持つ。サービスが増えるたびにStorage側の変更が必要。
- **Why not**: 密結合になり、「Storage Serviceは利用側を知らない」方針に反する。

### Alternative 2: 1つの共有システムバケットにプレフィックスで分ける
- **Pros**: バケットが1つで済む。
- **Cons**: プレフィックス単位のSTSセッションポリシーをSeaweedFSで別途検証する必要がある。ライフサイクル・容量・障害の分離ができない。
- **Why not**: すでにテスト済みのバケット単位の分離境界から外れ、監査ログの改ざん耐性の点でも不利。

### Alternative 3: 利用側に固定のアクセスキーを配る
- **Pros**: STS呼び出しが要らない。
- **Cons**: 長寿命の秘密が増え、ローテーション運用が必要になる。
- **Why not**: 既存のSTS経路を再利用すれば、短命の資格情報で済む。

## Consequences

### Positive
- Storage Serviceが利用側のサービスを知らない一方向依存を保てる。新サービスがシステムバケットを必要としても、Storage側の変更は要らない。
- 利用側の資格情報はバケット単位・短命になり、漏洩の影響範囲が1サービス・1用途に閉じる。
- 既存のSTS経路・`SessionPolicy`・platform RPCパターンを再利用でき、新しい認証の仕組みは増えない。

### Negative
- 利用側は起動時と資格情報の更新のたびにStorage Serviceへ依存する（ベストエフォートの起動とリトライで緩和）。
- バケット名が`ServiceName`に依存するため、サービス名の変更は新しいバケットになる（登録名は恒久とみなす）。
- システムバケットはProject単位のクォータを強制できない（ADR-0073のとおり、用途側で集計する）。

### Risks
- **サービス名の詐称**: `ServiceName`は信頼済みフラグとセットで検証済みの値だけを使い、リクエストのフィールドからは取らない。空の名前は拒否する。
- **`sys-`形式のポリシー注入**: `SessionPolicy`は`sys-<名前>-<purpose>`の厳格な形式のみ受け入れ、ワイルドカード・パスを含む名前は拒否する（TDDで網羅）。
- **実SeaweedFSでの分離**: 他サービスのシステムバケットと`bkt-`バケットに届かないことを、テナント側と同様に実コンテナのテストで確認する。
