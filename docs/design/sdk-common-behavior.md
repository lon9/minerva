# SDK 共通挙動の仕様（言語非依存）

[ADR-0152](../adr/0152-sdk-languages-typescript-and-python-first-aligned-with-function-runtimes.md) Decision 5 の「薄い層」を、言語をまたいで固定する挙動として一覧にしたもの。出典は`sdk/go`の実装。ここに書いた挙動のうち解決順序・更新・ページング・待機は、golden fixture（`sdk/testdata/`の`resolver.json`・`paging.json`・`poll.json`）をGoとTypeScriptが同じ入力で検証する。**実装の書き方は各言語の慣習に従い、挙動だけをそろえる。**

Goとの差は「Goとの差」の列に書く。差があるものは、Go側を直すかこの仕様を直すかを、fixtureを作る時に決める。

## 1. 認証情報の解決順序

| 優先 | 取得元 | 備考 | Goとの差 |
|---|---|---|---|
| 1 | 明示指定の ServiceAccount（`client_id`/`client_secret`） | env・保存済みは見ない | 同じ |
| 2 | 環境変数 `MINERVA_SERVICE_ACCOUNT_CLIENT_ID` + `MINERVA_SERVICE_ACCOUNT_CLIENT_SECRET` | 両方が空でないときだけ有効 | 同じ |
| 3 | Workload Identity（projected token） | トークンファイルが存在するときだけ有効。既定パスは `/var/run/secrets/minerva/workload-identity/token` | Goの`Resolver`にも追加済み（`GatewayURL`が設定されていて、トークンファイル（`WorkloadIdentityTokenPath`、既定は上記パス）が存在するとき）。TypeScriptも`gatewayUrl`が必要 |
| 4 | プロファイルに保存された ServiceAccount（`credentials.json`の`service_account_client_*`） | Node/CPython など、ファイルを読める環境のみ | 同じ（Goは3の位置） |
| 5 | プロファイルに保存された User の `refresh_token` | access token が有効期限内（3 章の余裕を引く）ならそのまま返す。そうでなければ更新 | 同じ |

- どれも無ければ、`no credentials configured`系のエラー（`unauthenticated`）。
- 固定トークン（`StaticToken`）は解決順序の外。指定されたら解決器より優先度は低く、`TokenSource`があればそちらを使う（Goは`TokenSource` > `StaticToken`）。

## 2. Client Credentials

- トークンエンドポイントへ`grant_type=client_credentials`。`audience`パラメータを必ず付ける。既定は`minerva-gateway`（付けないとゲートウェイが全APIで401を返す）。`scope`は指定があれば付ける。
- 解決器では、トークンURLはデバイスフロー用に渡されたトークンURLを流用する。

## 3. User の更新（refresh）

- access token が`expiry`の10秒前より前なら更新しない（Client Credentials の余裕と同じ。余裕が無いと、送信中に期限が切れて 401 になる）。
- 更新は**プロファイル単位で直列化**する（同時に呼んでも更新リクエストは1回、全員が同じ結果を受け取る）。
- **ほかのプロセスとも直列化する。** 更新の間は `credentials.json` のロック（4章）を持つ。同じ`refresh_token`を2回使うと、Hydraはログインごと無効にするため。ロックを取れなければ、`refresh_token`を使わずにエラーにする。
- 更新に入る時（ロックを取った後）、先に保存先を読み直す。すでに他の呼び出しが更新済みなら、それを使う（連続して2回更新しない）。
- 呼び出しの間で共有するトークン要求（Client Credentialsを含む）は、1つの呼び出しの中断や期限切れで打ち切らない。中断した呼び出しは自分だけ待つのをやめる。要求には要求自体の期限を付ける。
- 応答に`refresh_token`が無いときは、保存済みのものを引き継ぐ（Hydraは毎回ローテートしない）。
- 更新結果（`refresh_token`/`access_token`/`expiry`）を保存先へ書き戻す。書けなければエラー。

## 4. `credentials.json`

- パス: `$XDG_CONFIG_HOME/minerva/credentials.json`（無ければ OS のユーザー設定ディレクトリ。Linuxでは`~/.config/minerva/credentials.json`）。
- 形式: プロファイル名をキーにしたオブジェクト。値は次のフィールド。`expiry`以外は空なら出力しない。User と ServiceAccount は同じプロファイルで排他。

```json
{
  "default": {
    "refresh_token": "...",
    "access_token": "...",
    "expiry": "2026-12-06T12:00:00Z",
    "service_account_client_id": "...",
    "service_account_client_secret": "..."
  }
}
```

- 書き込み時: ディレクトリは`0700`、ファイルは`0600`で作る。他のプロファイルは保持する。
- 読み込み時の`0600`検証は**Goに無い**。TypeScript SDK では実装済み（group/other に権限があれば`unauthenticated`で拒否）。Goにも足すかは golden fixture 作成時に決める。
- 書き込みは、同じディレクトリの一時ファイルからの改名で行う。読む側はロックを取らないので、書きかけを見せない。
- 変える時（保存、削除、更新）は `credentials.json.lock` を持つ。CLIと全SDKで共通の約束で、変えるなら全言語を同時に変える（`flock` はNode.jsに無いので使わない）。
  - 取る: ファイルを排他的に新規作成し（`O_CREAT|O_EXCL`、`0600`）、中身に自分だけの乱数を書く。あれば50ミリ秒ごとにやり直し、45秒であきらめる。
  - 持っている間: 2秒ごとに更新時刻を書き換える。
  - Windowsでは、ほかのプロセスが開いているファイルを置き換えたり消したりできない。最長2秒、短い間隔でやり直す。消えかけのロックへの作成の拒否は、ロックがあるのと同じに扱う。
  - 放す: 中身が自分の乱数の時だけ消す。
  - 残されたロック: 中身と更新時刻が10秒変わらなければ、持ち主は落ちたとみなす。10秒は待つ側の単調時計で測り、ファイルの時刻とは比べない。別の名前に改名し、中身が残されたものと違えば（ほかの待ち手が先に取り直していた）、`link`で元に戻す。
- 存在しないファイル・プロファイルは、エラー（`no saved credentials for profile`）。

## 5. Workload Identity

- Connect の JSON エンコーディングで、`POST {baseURL}/paas.iam.v1.IamWorkloadIdentityService/ExchangeWorkloadIdentityToken`、`Content-Type: application/json`、ボディ `{"projectedToken": "<token>"}`。
- 応答は `{"accessToken": "...", "expiresInSeconds": <int>}`。どちらかが不正（JSONでない・型が違う・欠落）なら`malformed response`。応答ボディの上限は1 MiB、HTTPタイムアウトは10秒。
- projected token は**毎回ファイルから読み直す**（kubeletがローテートする）。前後の空白は除く。
- キャッシュ必須: 同じ projected token の`jti`は一度しか交換できない。
  - 有効期限の60秒前までは、キャッシュを返す。
  - 期限が近く、交換済みの projected token と同じものが読めたとき: キャッシュがまだ有効ならそれを返す。切れていれば`ProjectedTokenNotRotated`エラー。
  - 交換に失敗したが、キャッシュがまだ有効なとき: キャッシュを返し、10秒間は再試行しない。
  - 並行呼び出しは直列化する。
- エラー本文が Connect の`{"code","message"}`なら`code: message (http N)`、そうでなければ`http N`。
- この節の挙動は`sdk/testdata/workloadidentity.json`（時計を進めながらファイルと応答を差し替える手順形式）で3言語とも検証する。

## 6. 呼び出しごとのトークン付与とエラーの写像

- 全ての呼び出し（unary・ストリーム）で、開始時に1回トークンを解決して`authorization: Bearer <token>`を付ける。ストリームは開いた時点の1回だけ。
- 解決に失敗した時は、通信エラーではなく次のコードで返す。
  - コンテキストの期限切れ → `deadline_exceeded`、キャンセル → `canceled`
  - トークンエンドポイントが 5xx・429 → `unavailable`
  - ネットワークエラー → `unavailable`
  - 上記以外（資格情報が無い・拒否された）→ `unauthenticated`
- 呼び出しに期限が無い unary は、**既定30秒**で打ち切る（トークン解決も含む）。ストリームは打ち切らない。
- Workspaceの`ExecCommand`／`WriteFile`／`ReadFile`はPodの中で動き、30秒を超えることがある。期限が無ければ、`ExecCommand`は「コマンドの上限（`timeout_seconds`、未指定は30秒）＋15秒」、ファイルの2つは60秒にする。`GetExec`は「`wait_seconds`＋15秒」、`StartExec`は既定の30秒にする。`StartExec`は再試行しない。
- エンドポイント: `https://host[:port]`はTLS（既定443、システムルートで検証。パス・クエリ・ユーザー情報は不可）。`http://host:port`と`host:port`は平文。

- etagを持つ更新は`resource.etag`が必須である（ADR-0130）。SDKは読み取りも再試行も代わりに行わず、呼び出し側が渡した要求をそのまま送る。無ければ`invalid_argument`、古ければ`aborted`が返る。

## 7. ページング

- List系RPCは`page_token`/`next_page_token`。最初は空のトークン。
- 遅延評価で1件ずつ返す。`next_page_token`が空になったら終わり。
- エラーが出たらそのエラーを返して終了（以降は取得しない）。利用者が途中で止めたら、次のページは取得しない。

## 8. 待機（poll）

- サービスの有効化は `EnableService` が受付だけを返すので、各言語に `WaitServiceActive`（`ListEnabledServices` の状態が `ACTIVE` になるまで読む）を置く。対象のサービスを呼んで確かめない（拒否が数秒キャッシュされる）。
- `WaitApplication` / `WaitJob` は、状態が確定するか利用者の対処待ち（blocked）になるまで読み、失敗した状態もエラーにせず返す。有効なReleaseが無いApplicationは `STOPPED` で確定する。`WaitJob` は `ConfigNotFound` / `ImageUnavailable` でも返る。
- 作成の待ちは `WaitVolume` / `WaitEnvironment` / `WaitBucket` / `WaitTopic` / `WaitSubscription` / `WaitCustomDomain` / `WaitBackup` にも置く。状態が確定するかblockedで返る。利用者の次の操作を待つ状態でも返る（Volumeは `WaitingForFirstConsumer`、Environmentは `AwaitingProvisioning` / `NoWorkloadServiceEnabled`）。CustomDomainはDNSレコードが公開されるまで `PendingDNS` のまま待つ。`GetBackup` は無いので `WaitBackup` は `ListBackups` から探し、無ければ `NOT_FOUND` にする。CLIは対応する作成コマンドに `--wait` を持ち、`AVAILABLE` と上の待機状態以外で終われば失敗にする。
- 削除の待ちは `WaitDatabaseDeleted` / `WaitKVStoreDeleted` / `WaitVolumeDeleted` / `WaitTopicDeleted` / `WaitSubscriptionDeleted` に置く。`NOT_FOUND` か `DELETED` で成功し、blockedなら失敗、`PERMISSION_DENIED` などはそのままエラーにする。CLIは対応する削除コマンドに `--wait` を持つ。次のものには置かない: Application・Job・Function・Workspace（finalizerが無く、呼び出しが返る時点でAPIから消える。Podの終了はその後も続くが、APIからは観測できない）、CustomDomain（解放までを呼び出しの中で行う）、Bucket（猶予期間があり、削除は要求の受付）、Environment（行が消えた後もNamespaceの削除が続くので、`NOT_FOUND` が完了を意味しない）。
- IAMの変更（RoleBinding、Groupのメンバー、ロール）には状態も待ちも置かない。反映の遅れはキャッシュの伝播（Node AgentのL1は約5秒）で、リソースの状態ではないため。
- `get`を呼び、`done(値)`が真なら返す。そうでなければ`interval`待って繰り返す。既定の間隔は2秒（0以下の指定も2秒）。
- `get`が`Unavailable`か`DeadlineExceeded`で失敗したら、コンテキストが終わるまで読み直す（MCPの`wait_for_resource`と同じ。呼び出し頻度の上限`ResourceExhausted`は読み直さない）。期限の無いコンテキストでは、失敗が続いても待ち続ける。
- それ以外の失敗は、その時点の値とエラーを返す。
- コンテキストが終わったら、直近の値とコンテキストのエラーを返す。
- 読み取りが失敗し続けたまま終わった場合は、直近の失敗も分かるようにする（Goは両方を包む。Pythonは`DEADLINE_EXCEEDED`のメッセージと原因に入れる。TypeScriptは中断の理由をそのまま返すので含めない）。`get`中に終わった場合は、コンテキストのエラーと`get`のエラーの両方を保持する。期限切れの判定は、通信ライブラリ側のタイマーが先に発火することを考えて、締切時刻との比較でも行う。
- **待っても終わらない状態（blocked）は打ち切る。** 次の組は、人が対応するまで進まないので、失敗として理由を示す。固定データは`sdk/testdata/blocked.json`で、全言語とWeb Consoleが同じ判定を持つ。

  | phase | reason |
  |---|---|
  | `IN_PROGRESS` | `NonRootRequired`、`ImagePullFailed`、`ReadinessProbeFailed`、`OutOfMemory`、`CrashLoop` |
  | `DELETING` | `DeletionBlocked`（Taskが所有するものを消せない）、`AwaitingOperator`（Projectの削除が運用者待ち） |

AIサービスの`analyze_failure`と`design_architecture`のラッパーは、実行を開始してから、状態が終端になるまで`GetAiRun`を同じ規則で読み、結果を返す（開始の応答が終端なら読まない）。`FAILED`、または結果が無い終端（保持期間切れ）は、`status.reason`が指すコード（`ResourceExhausted`など。コードでない理由は`Unknown`）と`status.message`のエラーにする。

## 9. 依存の制約

- SDKは`pkg/`・`services/`に依存しない。依存するのは生成済みのprotoコード（`proto/`）だけ。各言語のSDKに、同等の機械的なテストを置く。

## 10. Secretの値のキャッシュ（ADR-0153 Decision 10）

fixtureは`sdk/testdata/secretcache.json`。

- `AccessSecretVersion`の成功応答を、**既定で60秒**メモリに保持する。TTLに0を指定すると無効。ディスクには書かない。
- キーは`project_id`・名前・版の指定（0は`latest`）。
- 期限は取得を始めた時刻から数える。
- 期限切れの項目は、クライアントごとに1つのタイマーで期限の時刻に消す（値を保存するときにも消す）。タイマーはプロセスの終了を妨げない（Pythonはイベントループのタイマー）。件数は1000件までで、超えるときは最も古いものを消す。
- エラーはキャッシュしない。期限が切れた後に取得できなければ、古い値を返さずにエラーにする。
- 返す値は呼び出しごとの複製で、呼び出し側が書き換えてもキャッシュは変わらない。
- 同じキーの同時の取得はまとめない（それぞれがサーバーを呼ぶ）。
- `AddSecretVersion`は冪等でないため、SDKは自動で再試行しない。
- キャッシュのキーに呼び出し主体は含まれない。**クライアントは主体ごとに作る**。呼び出しごとに別の利用者のトークンを使う用途（トークンを中継するプロキシなど）では、TTLを0にする。そうしないと、利用者Aが読んだ値が、権限確認も監査もなく利用者Bに返る。

## 11. ログの追従の再接続

サーバーは、ログの追従（`FollowBuildLogs`、`follow`を指定した`GetWorkloadLogs`）を、開始時のアクセストークンの期限（ADR-0139）で`DEADLINE_EXCEEDED`にして終える。最長時間では、ビルドログは`DEADLINE_EXCEEDED`、ワークロードログは正常終了になる（追い直さない）。SDKは追い直し、呼び出し側には続きだけを渡す。

- 呼び出し側の中断や期限切れでは追い直さない。ほかのコードはそのまま返す。
- 再接続の間隔は1秒。新しい内容が無く5秒未満で終わったストリームが3回続いたら、エラーを返す。
- ビルドログは毎回先頭から送られる（区切りは行の境界）。受け取り済みの長さを読み飛ばす。
- ワークロードログは、受け取った中で最も新しい行の30秒前（ただし最初に受け取った行の時刻より前にはしない）を`start_time`にして追い直し、受け取り済みの行（時刻・Pod・コンテナ・本文が同じもの）を1回ずつ除く。30秒はサーバーが追従で読み直す幅と同じで、書かれた後に遅れて取り込まれた行を拾う。30秒を超えて遅れた行は追従には出ない。追い直すときの`limit`は上限（int32の最大値。サーバーが切り詰める）にする。指定の`limit`は最初の読み取りのためのもので、そのまま使うと切断中の行が欠ける。それでもサーバーの上限（既定1000行）を超えた分は欠ける。

## Pythonで差が出そうな点

TypeScriptで確定した挙動（上の各章）をPythonに写すときに、書き方が変わる点。fixture（`sdk/testdata/`）の入出力は変えず、言語側で吸収する。

| 項目 | TypeScript | Pythonで変わる点 |
|---|---|---|
| 非同期モデル | 非同期のみ（`Promise`・`AsyncGenerator`） | **`asyncio`のみ**（2026-12-06決定）。同期APIは需要が出てから足す。足すなら、ページング（第7章）・待機（第8章）・更新の直列化（第3・5章）を同期版（`threading.Lock`）と非同期版（`asyncio.Lock`）で2通り持つことになる |
| ページング | `AsyncGenerator` | 同期は`Iterator`、非同期は`AsyncIterator`。「利用者が途中で止めたら次のページを取得しない」は、ジェネレータを閉じたとき（`close()`/`aclose()`）に満たす |
| 待機の打ち切り（第8章） | `AbortSignal`と締切時刻 | Pythonにはコンテキストに当たるものが無い。`timeout`（秒）と、非同期では`asyncio`のキャンセルで表す。「締切時刻との比較でも判定する」点は同じく必要（クライアント側のタイマーが先に発火するため） |
| 例外階層（第6章） | Connectのコード付き`ConnectError` | **決定（2026-12-06）**: 独自の階層は作らず、`connectrpc.errors.ConnectError`のコード（`unauthenticated`・`unavailable`・`deadline_exceeded`ほか）をそのまま使う。`asyncio.CancelledError`は握りつぶさず、そのまま伝える |
| 更新の直列化（第3・5章） | 同一profileのPromiseを共有 | 同じイベントループの中はタスクを共有する。プロセスをまたぐ直列化は4章のロックで、専用のスレッドが持つ（中断されても放すため）。Workload Identityの交換は一度きりなので、イベントループやスレッドをまたいでも1回にする（リクエストごとに`asyncio.run`を呼ぶ同期サーバーのため。`threading.Lock`を、ループを止めずに待つ） |
| クライアントを作る時期 | 呼び出しより前に作ってよい | 生成クライアントは最初の呼び出しで作る。中のHTTPクライアントは`fork`を越えると応答しなくなり、Functions Framework（gunicorn）は利用者のモジュールをimportした後に`fork`するため |
| ファイル権限（第4章） | `0600`を読み込み時に検証 | **決定（2026-12-06）**: `os.stat`で同じ検証をする。Windows（`os.name == "nt"`）では検証しない |
| 既定のタイムアウト（第6章） | unaryは30秒、ストリームは無し | `connect-python`の既定は異なるはずなので、明示的に30秒を設定する。ストリームは設定しない |
| 依存の制約（第9章） | importの機械検査 | `ast`でimportを走査し、`pkg`・`services`由来のモジュールを拒否するテストを置く |

`connect-python`は1.0前（0.9.0）のためバージョンを固定する（ADR-0152）。
