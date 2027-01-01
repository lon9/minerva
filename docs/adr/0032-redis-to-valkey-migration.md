# ADR-0032: L2キャッシュのミドルウェア/クライアントをRedisからValkeyへ移行する

**Date**: 2026-09-14
**Status**: accepted
**Deciders**: lon9, Claude

## Context

IAMのL2キャッシュ(ADR-0011の二層キャッシュ無効化方式、ADR-0019のdevice authorizationキャッシュ、ADR-0029のPrincipalFlagCache)は、Redis(`redis:7-alpine`) + `github.com/redis/go-redis/v9`クライアント + `testcontainers-go/modules/redis`(統合テスト)で構成されていた。Redisは2024年のライセンス変更(BSD系からRSALv2/SSPLへの移行)以降ライセンスの先行きに不確実性が残っており、ユーザーの意向により、Linux Foundation配下でBSD-3-Clauseライセンスを維持するオープンソースフォークのValkeyへ切り替えることにした。ValkeyはRESPプロトコル互換なので、サーバーイメージだけを差し替えクライアントはgo-redisのまま維持する案も選べたが、クライアントライブラリも含めた完全移行を選択した。

## Decision

1. **サーバー**: `docker-compose.yml`の`redis`サービスを`valkey`サービスに改名し、イメージを`valkey/valkey:8-alpine`に変更する。healthcheckは`valkey-cli ping`に変更する。
2. **クライアントライブラリ**: `github.com/redis/go-redis/v9`を`github.com/valkey-io/valkey-go` + `github.com/valkey-io/valkey-go/valkeycompat`に置き換える。`valkeycompat.Cmdable`はgo-redisの`redis.Cmdable`とほぼ同一のメソッドシグネチャ(`Get`/`Set`/`Del`/`Scan`、`.Bytes()`/`.Result()`/`.Err()`、`Nil`センチネル)を提供する互換アダプタであり、`db/cache`配下3ファイル(`EffectivePermissionsCache`/`DeviceAuthorizationCache`/`PrincipalFlagCache`)の実装ロジックは変更なしで移行できる。
3. **テスト基盤**: `github.com/testcontainers/testcontainers-go/modules/redis`を`.../modules/valkey`に置き換え、`db/dbtest/redis.go`を`db/dbtest/valkey.go`にリネームし`NewRedis`を`NewValkey`に改名する。`github.com/alicebob/miniredis/v2`(RESPプロトコルレベルのフェイクサーバー)はそのまま流用する - valkey-goはHELLO 3が失敗した場合RESP2に自動フォールバックする実装になっており、miniredisに対しても通常のGet/Set/Del/Scanコマンドは問題なく動作する(クライアントサイドキャッシュ機能を使わない限りRESP3必須の制約は関係しない)。
4. **接続設定**: go-redisの`PoolSize`(N本の固定コネクションプール)という概念がvalkey-goには存在せず、代わりに`PipelineMultiplex`(2^N本のTCPコネクションで自動パイプライニングする接続モデル)を持つ。`cmd/iam-admin`/`cmd/iam-authz`の環境変数`IAM_ADMIN_REDIS_ADDR`/`IAM_ADMIN_REDIS_POOL_SIZE`・`IAM_AUTHZ_REDIS_ADDR`/`IAM_AUTHZ_REDIS_POOL_SIZE`は、それぞれ`IAM_ADMIN_VALKEY_ADDR`/`IAM_ADMIN_VALKEY_PIPELINE_MULTIPLEX`・`IAM_AUTHZ_VALKEY_ADDR`/`IAM_AUTHZ_VALKEY_PIPELINE_MULTIPLEX`に改名する(破壊的変更)。デフォルト値は2026-09-09のresource-minimization方針を踏襲し、明示的に`0`(=1本のTCPコネクション、valkey-goの単一クライアントデフォルトである`2`(4本)より小さい)とする。

## Alternatives Considered

### Alternative 1: サーバーイメージのみValkeyに差し替え、go-redisクライアントは維持する
- **Pros**: RESPプロトコル互換のため変更が`docker-compose.yml`/`testcontainers`呼び出しのイメージ名だけで済み、リスクが最小
- **Cons**: 依存関係の実体はRedis社が保守するクライアントのままで、Valkey独自の将来的な拡張機能(クラスタトポロジ変更の検出方式など)を活用できない
- **Why not**: ユーザーがクライアントライブラリも含めた完全移行を明示的に希望したため

### Alternative 2: valkey-goのネイティブAPI(`client.Do(ctx, client.B().Get().Key(k).Build())`のビルダーパターン)を直接使う
- **Pros**: valkeycompatの互換レイヤーを挟まない分、理論上のオーバーヘッドがわずかに小さい
- **Cons**: `db/cache`配下3ファイルとその全テストを新しいAPIスタイルで書き直す必要があり、変更量・レビュー負荷・バグ混入リスクが大きい
- **Why not**: valkeycompatがgo-redis互換の形で同等の型安全性・エラーハンドリングを提供しており、現時点でネイティブAPI固有の機能(クライアントサイドキャッシュ等)を必要としていない(YAGNI)

## Consequences

### Positive
- ライセンスリスクを排除しつつ、`db/cache`の実装ロジックをほぼ無変更で移行できる
- `testcontainers-go/modules/valkey`がRedis用モジュールと1:1で対応するAPI(`Run`/`ConnectionString`)を持ち、統合テスト基盤の移行コストが低い

### Negative
- `PoolSize`→`PipelineMultiplex`の接続モデル変更に伴い、環境変数名(`IAM_*_REDIS_ADDR`等)が変わる破壊的変更が発生する
- `valkeycompat`はコミュニティによる互換レイヤーであり、go-redis本家ほど長期間の実運用実績があるわけではない

### Risks
- 本番デプロイ時に環境変数名の変更漏れがあると起動時の必須環境変数チェックで即座にエラーとなる(fail-fastなので気づきやすい)。`README.md`/`docs/guides/RUNBOOK.md`/`.env.example`の更新で周知する

## Related

ADR-0011(二層キャッシュ無効化方式)・ADR-0019(device authorizationキャッシュ)・ADR-0029(PrincipalFlagCache)が前提とするL2キャッシュの実装手段を置き換える。無効化方式・キー設計などアーキテクチャ上の方針自体は変更しない。
