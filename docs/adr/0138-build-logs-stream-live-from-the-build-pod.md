# ADR-0138: Buildの実行中ログは、サーバーストリームのRPCでBuild Podから直接流す

**Date**: 2026-11-20
**Status**: accepted
**Deciders**: lon9

## Context

`GetBuildLogs` は、Build終了後にログ用バケットへ書かれた全文を1回で返す（IMP-32）。実行中のBuildのログを読む手段が無く、利用者は終了を待つか、`FAILED_PRECONDITION` を見て再試行するしかない（IMP-67、DES-UX-25、PX-05）。`builds create --wait` は終了を待つだけで、途中経過は見えない。

Build Podは終了後もTTLの間は残る（アーカイブがPodから読む）。build-adminはワークロードクラスタごとのkubeconfigを持つ（`kubeclient.Registry`）ので、`pods/log` をフォローで読める。ワークロードログの追従（`workloadobs`）は同じ形のサーバーストリームとフォロー数の上限を既に持つ。

## Decision

1. `BuildService` に `FollowBuildLogs`（サーバーストリーム）を足す。リクエストは `GetBuildLogsRequest` と同じ3フィールド。応答は `content`（文字列の断片）。`GetBuildLogs` はそのまま残す（終了後の全文の取得）。
2. 認可は `GetBuildLogs` と同じ `builds.read`。権限キーは増やさない。ストリームは **MCPツールにしない**（`WatchNotifications` と同じ。MCPは1回の応答で返す）。
3. ログの出し方は `GetBuildLogs` と同じ形にする: init containerを仕様の順、次にmain containerを、それぞれ `==> name <==` の見出しの下に出す。1コンテナの上限は4 MiB（先頭を残す）。
4. 状態ごとの動き:
   - Build Podがある（実行中でも終了後でも）: Podのログをフォローし、全コンテナが終わったら正常に閉じる。まだ始まっていないコンテナは始まるか終わるまで待つ。
   - Podが無く、`status.logsRef` がある: アーカイブの全文を送って閉じる（`builds logs --follow` が終了済みのBuildでも動く）。
   - Podがまだ無く、Buildが終わっていない: Podが現れるまで待つ（上限あり）。
   - Podが無く、`logsRef` も無く、Buildが終わっている（`existing_image`、アーカイブ失敗など）: `FAILED_PRECONDITION`（`GetBuildLogs` と同じ文）。
5. ストリームの上限: Projectごとの同時フォロー数（`workloadobs` と同じ仕組み、既定5）、1本の最長時間（ADR-0083のBuild上限60分に余裕を足した65分）。超過は `RESOURCE_EXHAUSTED`。（2026-12-24追記）ストリームは開始時にだけ認証するので、呼び出し元のアクセストークンの期限でも `DEADLINE_EXCEEDED` で終える（ADR-0139）。クライアントは追い直し、受け取り済みの長さだけ読み飛ばす。
6. ワークロードクラスタの選択は、`workloadobs` と同じく、Serverが `EnvironmentClusterLookup` を直接持って行う（`ClusterInterceptor` はunaryだけを対象にしており、ストリームには手を入れない）。

## Alternatives Considered

### Alternative 1: `builds logs --follow` を、アーカイブされるまでのポーリングにする
- **Pros**: RPCを増やさない。小さい。
- **Cons**: 実行中の行が見えない。目的（実行中のログ）を満たさない。
- **Why not**: 利用者の要望は実行中のログである。

### Alternative 2: ログをバケットへ逐次書き、`GetBuildLogs` を部分読み出しにする
- **Pros**: 1つの読み出し経路。
- **Cons**: 追記できないS3互換ストアで部分書き込みの設計が要り、build-controllerの常駐負荷が増える。
- **Why not**: 実行中の閲覧のためにアーカイブの設計を変える利得が無い。

## Consequences

### Positive
- 実行中のBuildのログを、CLI・SDK（・Console）で追える。終了済みでも同じ呼び出しで動く。

### Negative
- build-adminがワークロードクラスタの `pods/log` を直接読む。kubeconfigの権限に `pods/log` の読み取りが要る（build-controllerが既に持つ）。
- フォロー中の接続が、Traefikとワークロードクラスタのapiserverを通って長く開く。

### Risks
- 長い1行（進捗表示）でバッファが膨らむ: 1コンテナ4 MiBの上限と行単位の読み取りで抑える。
