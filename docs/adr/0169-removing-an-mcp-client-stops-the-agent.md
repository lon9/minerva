# ADR-0169: エージェントの即時停止は、MCPクライアントの削除で行う

**Date**: 2026-12-17
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0155](0155-agents-are-primary-users-of-tenant-services.md)の決定8は、停止を「トークンが使えなくなり、作業場所と子の作業単位も止まる」までとする。[ADR-0165](0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)のMCPクライアントの削除は、同意とリフレッシュトークンを消すが、発行済みのアクセストークンは期限（10分）まで通る。Taskは残り、期限まで片付かない。

所有者の決定（2026-12-17）は次のとおり。

- 停止の単位はエージェント（利用者とMCPクライアントの組）。Task単位の停止（作業単位ごとの資格情報）は今回は作らない
- 停止の判定ができないときは拒否する
- ServiceAccountで動く無人のエージェントは、今回の対象にしない

## Decision

1. **利用者が自分のMCPクライアントを削除する操作が、停止である。** RPC、CLI、Consoleは既存の`DeleteMcpClient`を使い、新しい操作は足さない。削除できるのは、その利用者だけである（MCPのツールではないので、エージェントは呼べない）。
2. **削除は、最初に停止の記録をIAMのDBに書く。** `(user_id, client_id)`を書いてから、Hydraの同意とクライアントを消す。Hydraの削除が失敗しても停止は効き、削除は呼び直せる。`client_id`は再利用されないので、解除の操作は作らない。記録は8日（Taskの最長期限7日より長い）で消し、Hydraの削除が終わっていないものは残す。
3. **IAM Authzが拒否する。** ForwardAuthは、停止した組のMCPのトークンを403で拒否し、人に知らせて作業をやめるよう本文で返す。停止の一覧は5秒だけメモリに持ち、読めないときは503で拒否する（[ADR-0139](0139-user-deactivation-and-revocation-bounded-by-the-access-token-lifetime.md)の利用者の無効化と同じ形）。人のCLI・Console・SDKのトークンは、この判定を通らない。
4. **関数の公開URLも拒否する。** `workload-auth`はMCPのトークンのときだけ`CheckPermission`に`client_id`を渡し、IAM Authzは停止した組を「不許可」にする。`workload-auth`とnode agentのキャッシュは、`client_id`を鍵に含める。
5. **Taskは`project-admin`が閉じる。** 15秒ごとの片付けで、開いているTaskの`(作成者, client_id)`をIAMの内部RPC（`CheckRevokedMcpClients`）に問い合わせ、停止した組のTaskを`CloseTask`と同じ状態にする。子のTaskと、Taskが所有するEnvironment（中の作業場所を含む）・Bucketなども片付く。IAMに問い合わせられない回は、次の回にやり直す。

停止が効くまでの時間は次のとおり（目標であり、上限のキャッシュの値から出した）。

| 対象 | 時間 |
|---|---|
| Gatewayへの新しい呼び出し（MCPのツール、`wait_for_resource`の次の問い合わせを含む） | 約5秒 |
| 関数の公開URL | 約40秒（`workload-auth`の許可のキャッシュ30秒とnode agent） |
| Taskを閉じ始める | 約20秒。削除が終わるまでの時間は中身による |

## 開くものと閉じるもの

- **閉じるもの。** 権限は増えない。発行済みトークンの10分の隙間が、約5秒になる。
- **新しく起きること。** クライアントを削除すると、そのエージェントが作った開いているTaskが、人の確認なしで閉じ、中のDatabaseとKVも消える。古いクライアントの整理のつもりで削除しても同じである。Consoleの確認の文とCLIのヘルプに書く。放置しても期限（最長7日）で消えるものが、早まる。削除保護のあるDatabaseは残り、Taskは理由を示して止まる。
- **最も安全な代替。** Taskを閉じずにトークンだけ拒否する。データは残るが、作業場所とアプリが期限まで動き続け、ADR-0155の決定8を満たさないので採らない。

## 止まらないもの

- **ServiceAccountのエージェント。** 鍵があればトークンを取り直せる。止めるには、ロールの取り消しか削除を使う。発行済みのトークンは最長10分残る。
- **Taskの外で作ったもの。** 作業場所は自分の期限まで、アプリやDatabaseは削除するまで残る。作業場所で実行中のコマンドは、その作業場所が消えるまで動く。
- **接続済みのストリーム。** ForwardAuthは開始時に1回だけ見る（通知の監視、ログの追跡など）。
- **発行済みの別の資格情報。** 署名付きURL、Databaseの接続情報、`IssueCredentials`の一時資格情報は、それぞれの期限まで使える。
- **自分で削除していない停止。** 30日使わないクライアントの掃除は、停止を記録しない（使えるトークンが残っていないため）。

## Alternatives Considered

### Alternative 1: 拒否の一覧をValkeyに置く
- **Pros**: 問い合わせが軽い。期限で自然に消える。
- **Cons**: Valkeyが空で再起動すると、停止が黙って解ける。「読めなければ拒否」にしても、エージェントの全通信がValkeyに依存する。
- **Why not**: IAM Authzは利用者の無効化で同じ形をPostgresで持っており、DBにはもともと依存している。所有者の「読めなければ拒否」は、そのまま満たす。

### Alternative 2: Task単位の資格情報
- **Pros**: 1つのTaskだけを止められる。ADR-0155の決定7も満たす。
- **Cons**: 全サービスの認可と、エージェントのトークンの取り方が変わる。
- **Why not**: 今回は作らないと決定した。

### Alternative 3: 停止のRPCを別に足す
- **Pros**: 削除と停止を分けられる。
- **Cons**: 3言語SDK・CLI・Consoleが増え、「停止したが削除していない」状態と解除が要る。
- **Why not**: 削除は停止を含むべきで、分ける利点が小さい。

## Consequences

### Positive
- 利用者の操作1つで、エージェントの呼び出しと、そのTaskが止まる。

### Negative
- MCPの呼び出しの認可に、IAMのDBの読み取りが加わる（5秒に1回）。
- `project-admin`からIAMへの問い合わせが増える（開いているTaskがあるときだけ）。

### Risks
- 確認の文を読まずに削除すると、必要なデータが消える。
