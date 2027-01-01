# ADR-0168: LLMのキーは作業場所に置かない。中継の方式は、使う場面が決まるまで決めない

**Date**: 2026-12-17
**Status**: accepted
**Deciders**: lon9, Claude

## Context

作業場所の中でLLMを呼ぶ（エージェントを動かす、LLMを呼ぶコードを試す）には、APIキーが要る。作業場所にキーを置くと、そこで動くコードがすべて読め、悪意ある指示を受けたエージェントが外へ送ることもできる。このため、キーを持つ中継を外に置き、中継がキーを付け加える案があった。

今は、エージェントは作業場所の外（利用者の手元など）で動き、作業場所はコマンドの実行に使う。作業場所の中でエージェントを動かすかは決めていない（[設計書](../design/agent-platform-design.md) 10章）。

## Decision

1. **作業場所にLLMのキーを置かない。**
2. **中継は今は作らない。方式は、作業場所の中でLLMを呼ぶ場面が決まってから決める。** それまで下の実機の確認を、判断の材料として残す。

## 実機の確認（2026-12-17、Kind、`envoyproxy/envoy:distroless-v1.36-latest`）

Envoyの[credential injector](https://www.envoyproxy.io/docs/envoy/latest/configuration/http/http_filters/credential_injector_filter)（generic）を、使い捨てのnamespaceで確かめた。送り先は受け取ったヘッダーを返すだけのもので、実際のLLMのAPIは呼んでいない。

| 確認 | 結果 |
|---|---|
| `header: x-api-key`、接頭辞なし | 付け加わる |
| クライアントが仮の`x-api-key`を送る（`overwrite: true`） | 中継の値に置き換わる |
| クライアントが`Authorization`を送る | そのまま送り先へ届く。使うなら中継で削除する |
| キーのSecretを更新する（ファイルのSDS） | 再起動なしで約68秒後に新しい値になった |
| 設定に`node.id`と`node.cluster`が無い | 起動しない |
| 通信が`NONE`の作業場所と同じ形の拒否ルール（`egressDeny`）に、中継への許可を足す | 届かない。拒否が優先する |
| 中継用のラベル値を拒否の対象から外し、中継だけを許可する（gVisorのPod） | 中継はPodのIPとClusterIPで届く。公開インターネットとKubernetes APIは届かない |
| 同じ状態で、中継をService名で呼ぶ | 届かない（DNSを開けていないため） |
| 同じ状態で、中継の管理ポート | 届かない（管理ポートは127.0.0.1で、許可した通信は8080だけ） |

ラベルを後から付け替えたPodは、直後の数回は中継へ届かなかった（原因は未確認）。作成時からラベルを持つPodは届いた。

Envoyの文書は、この拡張は本番での実績が少なく、安全性の評価が定まっていないとしている。

## 方式を決めるときの論点

- **キーの持ち主。** [ADR-0128](0128-ai-credentials-byok-in-dedicated-ai-service.md)は、復号したキーを`ai`の外に出さない。Envoyに同じキーを持たせるには、この決定を変える必要がある。
- **上限と記録。** `ai`には1日のトークン上限と使用量の記録がある。Envoyの中継には無い。
- **中継を使える主体。** 作業場所はServiceAccountトークンもSecretも持たない。通信の経路だけで区別するか、中継にだけ使える短命の資格情報を渡すかを決める。
- **通信。** `NONE`の作業場所に中継を開くには、拒否ルールの対象から外す値を足す。DNSを開けるとそれ自体が外への経路になるので、アドレスを直接渡す。
- **HTTPSのプロキシは使えない。** クライアントが中継を接続先（`ANTHROPIC_BASE_URL`など）にする形でだけ付け加えられる。CONNECTのトンネルの中身は書き換えられない。

## Alternatives Considered

### Alternative 1: `ai`サービスが中継する
- **Pros**: キーが`ai`から出ない。トークンの上限と使用量の記録が効く
- **Cons**: LLMのストリーミングの通信が`ai`に載る。中継の認証を作る必要がある
- **Why not**: 使う場面が無いうちは作らない。作る場合の第一候補

### Alternative 2: Envoyが、作業場所用に別に登録したキーを付け加える
- **Pros**: `ai`を変えない
- **Cons**: トークンの上限と使用量の記録が無い。常駐が増える
- **Why not**: 同上

### Alternative 3: Envoyが`ai`のキーを受け取って付け加える
- **Pros**: 利用者の登録が1回で済む
- **Cons**: ADR-0128の変更が要る
- **Why not**: 同上

## Consequences

### Positive
- LLMのキーが作業場所に入らない
- 使われないうちの常駐と開く通信が増えない

### Negative
- 作業場所の中からは、minervaの仕組みではLLMを呼べない

## Related

[ADR-0128](0128-ai-credentials-byok-in-dedicated-ai-service.md)、[ADR-0155](0155-agents-are-primary-users-of-tenant-services.md)、[ADR-0161](0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)
