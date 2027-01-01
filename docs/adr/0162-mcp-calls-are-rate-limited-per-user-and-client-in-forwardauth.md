# ADR-0162: MCPの呼び出しは、ForwardAuthで利用者とクライアントの組ごとに頻度を制限する

**Date**: 2026-12-14
**Status**: accepted
**Deciders**: リポジトリ所有者（数える単位、既定値、Valkeyが止まったときの扱い）

## Context

エージェントは、止まらないループで呼び出しを続けることがある。クォータは作ったリソースの数を数え、呼び出しの回数は数えない。Gatewayには利用者ごとに毎秒100回（瞬間200回）の上限があるが（`minerva-principal-ratelimit`）、CLIやConsoleと共通で、Traefikのレプリカごとに数えるため、毎秒数回のループは止まらない。

MCPクライアントのトークン（`minerva-mcp`）は、アダプタを通さずGatewayを直接呼べる（[ADR-0034](0034-mcp-adapter-streamable-http-oauth-resource-server.md)）。アダプタで数えても境界にならない。また、MCPクライアントは固定の1クライアントを共有するので、エージェントは区別できない。

## Decision

1. IAM AuthzのForwardAuthが、MCPクライアントのトークンの要求を、**利用者と`client_id`の組ごと**に数える。CLI、Console、サービスアカウントのトークンは数えない。scopeで拒否した要求も数えない
2. 上限は**1分300回と1時間3,000回**の固定窓。`IAM_AUTHZ_MCP_RATE_LIMIT_PER_MINUTE`と`IAM_AUTHZ_MCP_RATE_LIMIT_PER_HOUR`で変え、0でその窓を外す。上限で拒否した要求は数えない（1分の上限に達して再試行しても、1時間の分は減らない）
3. 回数はValkeyに置き（`iam:mcp_rate:<窓の秒数>:<利用者>:<client_id>`、[ADR-0158](0158-ephemeral-data-goes-to-valkey-and-shared-instances-separate-each-service.md)）、全レプリカで合算する。常駐するものは増やさない
4. 超えた要求はHTTP 429と`Retry-After`で拒否する。文面は待つ秒数を示し、gRPCには`RESOURCE_EXHAUSTED`、他はConnectの`resource_exhausted`で返す。scopeの拒否（403）も同じ作りにした
5. **Valkeyが応答しない場合は通す。** ログと`minerva.authz.mcp_rate_limit.calls`（`outcome`は`allowed`、`limited`、`error`）に残す

数えるのはGatewayへの要求で、ツールの呼び出しではない。`wait_for_resource`は2秒ごとに読み直すので、待ち1件で1分に最大約30回になる。アダプタの中だけで終わる処理は数えない。

## Alternatives Considered

### Alternative 1: MCPアダプタの中で数える
- **Pros**: 実装が最も小さい。ツールの呼び出し単位で数えられる
- **Cons**: トークンでGatewayを直接呼べば回避できる。レプリカごとに数える
- **Why not**: 上限が効かない経路が残る

### Alternative 2: Projectごとに数える
- **Pros**: クォータと同じ単位
- **Cons**: 1つの暴走が、同じProjectの他の利用者を止める。ForwardAuthは要求の本文を読まないので、Projectが分からない
- **Why not**: 影響が広がる

### Alternative 3: Valkeyが応答しないときは拒否する
- **Pros**: 上限が効かない時間が無い
- **Cons**: Valkeyの停止で、すべてのMCPの呼び出しが止まる
- **Why not**: この上限は負荷を抑えるためのもので、トークンに何ができるかは、上限と無関係に毎回判定する

## Consequences

### Positive
- 呼び出し続けるエージェントが、利用者の操作を待たずに止まる
- エージェントは、返る文面で待つ時間が分かる

### Negative
- MCPの要求ごとにValkeyの往復が1回増える
- Valkeyが止まっている間は、MCPの要求に最大200msの遅れが加わる（Kindの停止時の実測は1回あたり約200ms）
- 同じ利用者が同じクライアントで動かす複数のエージェントは、合算される。今は全員が`minerva-mcp`なので、実際には利用者ごとである
- 固定窓なので、窓の境目をまたぐと、短い間に上限の2倍まで通る
- `ai`の原因分析と構成設計は、呼び出し元のトークンでGatewayを読むので、MCPから始めた実行の読み取りも同じ上限に数える。上限に近いと、分析の途中のツール呼び出しが拒否される

### Risks
- **エージェントがCLIの認証情報を読める環境では回避できる。** CLIのトークンは数えない。安全の境界ではなく、MCPを使う暴走を抑える仕組みとして扱う
- Valkeyが止まっている間は、この上限が無い。Gatewayの毎秒100回の上限は残る
- エージェント単位の上限は、エージェントの識別を決めてから検討する

## 更新（2026-12-16）: 利用者あたりの合算の上限

[ADR-0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)でエージェントが自分のクライアントを登録するようになり、「利用者と`client_id`の組ごと」はエージェントごとの上限になった。クライアントを増やして回避されないように、**利用者ごとに全クライアント合算で1分900回と1時間9,000回**の窓を足した（`IAM_AUTHZ_MCP_USER_RATE_LIMIT_PER_MINUTE`と`_PER_HOUR`、0で外す。鍵は`iam:mcp_rate_user:<窓の秒数>:<利用者>`）。どれかの窓が一杯なら、どの窓にも数えずに拒否する。上の「利用者ごとである」「固定の1クライアント」の記述は、この更新の前のものである。
