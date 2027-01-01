# ADR-0186: 本番の1クラスタの構成では、トレースを既定で無効にする

**Date**: 2026-12-26
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0040](0040-jaeger-as-self-hosted-trace-backend.md) のJaegerは、本番の構成（1クラスタ、3ノード）でも既定で入っていた。使うのは人が調査する時だけで、依存するサービスもアラートも無い。約500MBのメモリと1つのボリュームを使い、2026-12-26の実環境では、保存領域を使い切って落ち続けた。

## Decision

1. **Jaegerと `otel-collector` は、`MINERVA_TRACING` を設定した時だけ入れる。** Collectorの送り先はJaegerだけなので、2つを一緒に切り替える。
2. **無効の時は、各サービスとTraefikもトレースを送らない。** 聞き手の無い宛先へ、再送とエラーのログを続けさせない。
3. **複数クラスタの構成（試験的）は変えない。** ワークロードクラスタがmTLSでPlatformへ送る設定（[ADR-0131](0131-workload-clusters-export-traces-directly-to-the-platform-collector.md)）と組になっている。

手順は [production-install.md](../guides/production-install.md) の5.2にある。

## Alternatives Considered

### Alternative 1: 既定で入れたままにし、保存領域を広げる
- **Pros**: 障害が起きた時点のトレースが残っている。
- **Cons**: 見る人のいない間もメモリとボリュームを使い、監視の対象が1つ増える。
- **Why not**: メトリクス、ログ、アラートで気づけない障害は、実環境の試験では無かった。

### Alternative 2: Jaegerだけを外し、Collectorを残す
- **Pros**: 後から別の保存先へ送るのが簡単。
- **Cons**: 送り先の無いCollectorが動き続ける。
- **Why not**: 使わないものを動かすだけになる。

## Consequences

- 起きた後の障害を、トレースで遡って調べることはできない。有効にしてから再現させる。
- 有効と無効の切り替えで、サービスのPodが入れ替わる。
