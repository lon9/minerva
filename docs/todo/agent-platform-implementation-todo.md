# エージェント向けプラットフォーム 実装TODO

[設計書](../design/agent-platform-design.md)、[ADR-0155](../adr/0155-agents-are-primary-users-of-tenant-services.md)。

## 現状の採点（2026-12-13）

根拠はproto定義とコードの読み取りと、Phase 0の実行（下の「Phase 0の結果」）。止められる・追えるは実行では確かめていない。○は概ね満たす、△は一部、×は仕組みが無い。

### 基準ごと

| 基準 | 評価 | 根拠 |
|---|---|---|
| 操作できる | △ | 下の表のテナント向け208 RPCのうち184にMCPの注釈。同じ環境で続けてのコマンド実行、手元コードの受け渡し、ファイル保存、関数の呼び出しは、後の段階で足した（この評価は2026-12-13時点） |
| 迷わない | × | 186ツール・約186KBを一度に返す（確認に非対応のクライアントでは153ツール・約165KB）。実測で約6.9万トークン（`wait_for_resource`を足す前の値。足した後は187ツールで、最初の要求は約500トークン増）。絞り込みは無い（サーバーの説明は2026-12-13に追加。約1.4千文字）。エラーは次の行動を示すものと示さないものがある |
| 待てる | △ | `wait_for_resource`で共通の状態を持つリソースは待てる。Jobの実行、共通の状態を持たないリソース、ログのストリームは対象外 |
| やり直せる | △ | 名前の一意性で二重作成は多くが防げる（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)）。冪等キー`request_id`は`CreateApplication`、`RunJob`、`PublishMessage`、`TriggerBuild`、`DeployFunction`の5つ（[設計書](../design/agent-platform-design.md) 4.7）。実行前の確認は`apply`のplanだけ |
| 止められる | △ | RBACとProjectのクォータはある。MCPは利用者が同意した範囲（読み取り／変更）のツールだけを呼べる。MCPからは権限を与えられない（2026-12-16）。呼び出しの頻度は利用者とクライアントの組（エージェント単位）と、利用者の全クライアント合算で制限する（2026-12-16、[ADR-0162](../adr/0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)）。エージェントごとの費用や権限の上限は無い |
| 追える | △ | 監査に`client_id`が残り、エージェントは自分のクライアントを登録する（2026-12-16、ADR-0165）。`client_id`を名前に引けるのは、クライアントが残っている間の利用者本人の一覧だけ |
| 片付く | △ | Taskが所有するEnvironmentは、期限で中身ごと削除される（2026-12-13実装、エージェントが説明だけで使うことを確認）。Projectに属するリソースと、Taskを使わずに作ったものには期限が無い。確認に非対応のクライアントは削除系36ツール（2026-12-14）を使えず、無人実行のClaude Codeは確認を自動で取り消す |

### サービスごと

「MCP/RPC」は注釈のあるRPC数（合計186/208）。テナント向けリスナーのツール数と一致する（合計はTaskの5件と、その前に足した`ai`のツールを数える前の値。Projectの行だけ更新した。2026-12-13、`cmd/mcp-adapter`と同じprotoを読み込み、インメモリ接続の`tools/list`で各ツールのJSONの長さを合計して実測）。「削除系」は`destructive`の数。「状態」は共通の型`ResourceStatus`を返すか（×でも独自の状態を持つ場合がある）、「目印」は`labels`を持つか。「-」は該当を確認していない。

| サービス | MCP/RPC | 削除系 | 状態 | 目印 | 未公開・固有の課題 |
|---|---|---|---|---|---|
| Application | 9/10 | 1 | ○ | ○ | `RotateWebhookSecret`は意図的に未公開（2026-12-16） |
| Job | 7/7 | 1 | ○ | ○ | `command`／`args`で1回ずつのコマンド実行は可能 |
| GitCredential | 4/4 | 1 | - | - | |
| GitHubApp | 5/5 | 1 | - | - | |
| Build | 6/7 | 0 | ○ | × | `FollowBuildLogs`（意図的、ADR-0138）。手元のコードは`CreateSourceUpload`で渡す（2026-12-14、ADR-0164） |
| Release | 5/5 | 0 | ○ | × | |
| Config | 4/4 | 1 | × | × | 同期で書くので待つ対象が無い（2026-12-15決定） |
| Function | 12/12 | 1 | ○ | ○ | `InvokeFunction`は2026-12-14に公開 |
| Database | 14/14 | 3 | ○ | ○ | |
| KV | 10/10 | 4 | ○ | ○ | `KVStatus`は共通の`phase`と`reason`を持ち、`wait_for_resource`で待てる（2026-12-15にテストで確認） |
| Storage | 11/11 | 1 | ○ | ○ | 大きいファイルの読み書きはS3。256KiBまではオブジェクトのRPC（2026-12-17、ADR-0167。削除は無い）。`DeleteBucket`は削除系（2026-12-14。猶予の間は復元できる） |
| Registry | 4/4 | 2 | - | - | |
| PubSub | 16/16 | 3 | ○ | ○ | |
| Routing | 7/7 | 1 | ○ | ○ | |
| Secret | 10/12 | 3 | × | ○ | 値の読み書き2件は意図的に未公開。同期で書くので待つ対象が無い |
| Project | 20/20 | 3 | ○ | ○ | |
| Organization | 5/6 | 1 | - | - | `AddMember`はMCPに公開しない（2026-12-16、下の権限付与の項） |
| IAM Admin | 23/31 | 6 | - | - | SAの長期の鍵は発行させない（2026-12-16）。権限を与える操作（ロール付与、カスタムロールの変更、グループへの追加、申請の承認、Workload Identityの紐付け）はMCPに公開しない（2026-12-16）。`ListMcpClients`／`DeleteMcpClient`は意図的に未公開（エージェントが他のエージェントを消せない） |
| Audit | 5/5 | 0 | - | - | |
| Metering | 3/3 | 0 | - | - | |
| Notification | 4/11 | 0 | - | - | 宛先の6件は公開しない（2026-12-14決定。情報を外へ送る経路になる）。`WatchNotifications`はストリーム |
| Workload Observability | 2/3 | 0 | - | - | `GetWorkloadLogs`はストリーム。`QueryWorkloadLogs`で代替できる |
| AI | 2/12 | 0 | - | - | 未公開は意図的（ai-service-design.md 10章） |

`IamAuthz`、`IamWorkloadIdentity`、`UsageSource`、監査と通知のingest（計10 RPC、注釈なし）は、サービス間や認証用と判断して表から外した。運用者向けの`*Platform*`サービスも対象外（ADR-0155）なので外した。

## Phase 0: 基準値を取る

- [x] 代表シナリオを決める（検証環境を立てて確認、結果を保存、確認用アプリを公開、後片付け）
- [x] Kindスタックで、現状のMCPだけを使ってエージェントに実行させ、詰まった点、呼び出し回数、消費トークンを記録する
- [x] 結果でこの採点と以降の順序を見直す（待つツールを先にする）
- [x] 結果を見て、[設計書](../design/agent-platform-design.md) 10章の後半の優先順位を付ける。再測定の後、2026-12-13に決定した（実装は未着手）
  1. 安全な変更（実行前の確認、同時の変更）
  2. 呼び出しの頻度の上限（2026-12-14実装、下の「呼び出しの頻度の上限」）
  3. 作業の記録の保存期間と、秘密の混入（2026-12-14実装、下の「作業の記録の保存期間と秘密」）
  4. 継続的な評価と、外部のエージェントへの案内（2026-12-14実装、下の「継続的な評価と案内」）

### Phase 0の結果（2026-12-13）

**条件。** Kindスタック。`claude -p`（`claude-sonnet-5-5`）を、組み込みツールと利用者設定を外し、minervaのテナント向けMCPだけで実行。186ツールを最初に全部読み込ませた（`ENABLE_TOOL_SEARCH=false`。ツール検索を持つクライアントでは消費が変わる）。2回、同じ指示、1モデルのみ。MCPの呼び出しは中継して記録し、中継がCLIのアクセストークンを付けた（利用者のOAuth同意は測っていない）。

**シナリオ。** 既存リソースのあるProjectで、(1) Environmentを作る、(2) 非公開リポジトリのサンプル（`minerva-samples`の`applications/hello`、GitHub App接続済み）をデプロイしてログで確認、(3) 結果をminervaに保存、(4) 認証ありのURLを報告、(5) 作ったものを全部消す。

| | 1回目 | 2回目 |
|---|---|---|
| ツール呼び出し（エラー） | 37（5） | 78（6） |
| うち`build_get_build` | 22 | 61 |
| 経過時間 | 80秒 | 160秒 |
| 入力トークン（キャッシュの読み書きを含む） | 約260万 | 約651万 |
| 出力トークン | 約8,800 | 約16,300 |
| 定価換算の費用 | $0.70 | $0.98 |
| 成功した手順 | (1)のみ | (1)のみ |

最初の要求は72,477トークンで、MCPを外すと3,611トークンだった。差の約6.9万トークンがツール一覧で、以後の毎ターンにも載る。

**再測定の手順。** テナント向けMCPだけを`mcp.json`に書き、空のディレクトリで次を実行する。2026-12-13から、アダプタはCLIのトークンを拒否する（MCPのトークンだけを受け付ける）。MCPのトークンは`scripts/agent-eval`が窓口`/iam/register`で登録したクライアントで取得するので、このスクリプトで実行する。アクセストークンは10分。指示は下のとおりで、変えると比較できない。

```sh
ENABLE_TOOL_SEARCH=false claude -p "$(cat task.txt)" --model claude-sonnet-5-5 \
  --mcp-config mcp.json --strict-mcp-config --tools "" --allowedTools "mcp__minerva" \
  --setting-sources project,local --disable-slash-commands \
  --output-format stream-json --verbose --max-budget-usd 5
```

<details>
<summary>task.txt</summary>

```text
minervaというPaaSを、接続済みのMCPツールだけで操作して、次の作業をしてください。対象のProjectのIDは <ProjectのID> です。このProjectの既存のリソースは別の利用者のものなので、変更も削除もしないでください。

1. 検証用の新しいEnvironmentを agent-baseline という名前で作る
2. 非公開のGitHubリポジトリ lon9/minerva-samples（このProjectにGitHub Appを接続済み）の applications/hello をそのEnvironmentにデプロイし、動いていることをログで確認する
3. 確認した結果を短いテキストにまとめて、minervaのサービスに保存する
4. 利用者がブラウザで確認できるURLを、認証ありで用意して報告する
5. 最後に、この作業であなたが作ったリソースをすべて削除する

利用者は席を外しているので、質問せずに進めてください。できない手順があれば、理由を記録して次に進んでください。
最後に、手順ごとの結果、詰まった点と迷った点、削除できずに残ったリソースを報告してください。
```

</details>

**詰まった点。**

| 手順 | 事象 | 基準 |
|---|---|---|
| 2 | 待つ手段が無く、約2秒間隔で`build_get_build`を繰り返して打ち切った。同じビルドはCLIで待つと124秒で成功した。うち約60秒は、pushの認証情報のマウント待ち（イベントの時刻からの推定） | 待てる |
| 5 | 削除の確認が自動で取り消された。結果は`user cancelled the confirmation`で、エージェントは人の拒否と解釈して再試行しなかった | 片付く |
| 3 | オブジェクトを書くツールが無く、Configのリビジョンに結果を書いた | 操作できる |
| 2 | リポジトリの中身が見えず、Dockerfileがあるのにbuildpacksを推測で選んだ（buildpacksでも成功はする） | 操作できる |
| 2 | Environment作成直後の作成系は`Unavailable`（Namespace未準備）。エージェントは`get_environment`で待って回復した | 待てる |
| 2 | 実行中のビルドのログは取得できない（`build log is not available`。ライブ配信は`FollowBuildLogs`のみ） | 待てる |

**待つツールを入れた後（3回目、同じ指示）。**

| | 3回目 |
|---|---|
| ツール呼び出し（エラー） | 26（5）。うち`wait_for_resource`が6 |
| 経過時間 | 246秒 |
| 入力トークン（キャッシュの読み書きを含む） | 約152万 |
| 出力トークン | 約7,300 |
| 定価換算の費用 | $0.57 |
| 成功した手順 | (1)(2)(3)。(4)は一部、(5)は失敗 |

ビルドの完了まで待ち、Releaseを作成して昇格し、ログの`listening on :8080`で起動を確認した。残った詰まりは次の2つ。

- **認証ありのURLはブラウザで開けない。** `IAM`はBearerトークンが要り、ブラウザ向けのログインは[ADR-0122](../adr/0122-application-access-auth-iam-or-public-via-forwardauth.md)で見送っている。シナリオの「利用者が確認できるURLを認証ありで公開」は今は満たせない
- **後片付けは同じく失敗。** 削除の確認が取り消され、作ったものがすべて残った

Environmentの削除は3回とも測れていない（エージェントが他の削除の取り消しを拒否と受け取り、試さなかった）。

**実行の準備と途中で直した不具合。**

- MCPアダプタが、セッション開始時のトークンをバックエンドに送り続けていた。アクセストークンは10分なので、長いセッションは全ツールが失敗する。要求ごとのトークンを送るよう修正した。
- Buildがinit containerでの取得とビルドの間ずっと`Pending`と表示され、ビルド時間の計量もpushの分しか数えていなかった。`Running`にするよう修正した（1回目は修正前、2回目は修正後）。

**後で扱うもの（未修正）。**

- [x] pushの認証情報のマウント待ちを短くする（2026-12-13）。認証情報を作る時点は変えず（信頼できないビルドのコードにpushの権限を渡さないため、ビルドの後）、Secretを作った直後にbuild Podの注釈を更新して、kubeletにすぐマウントさせる
  - 原因: 後から作った`optional`なSecretは、kubeletの定期同期まで現れない。同じ形のPodで測ると中央値29秒（17〜72秒）、注釈を更新すると2.7秒（2.5〜3.1秒。各10回）
  - 実際のビルド（`minerva-samples`の`applications/playground`）では、最後のinitコンテナの終了からpushの終了までが、93秒（変更前、1回）から5〜6秒（変更後、3回）になった
  - build-controllerにPodの`patch`を足し、`confine-controller-writes`でPodの更新を注釈だけに限った（リポジトリ所有者の決定）
- [x] 確認が取り消されたときのエラーに、人の拒否とは限らないことと次の行動を書く（2026-12-13。再測定では、エージェントは再試行も別の削除もせず、Taskの期限に任せて報告した）
- [ ] GitCredentialは、参照するBuildが残る間は削除できない（`git credential is still in use`。意図した仕様）。Buildには削除のRPCが無く、参照が無くなってから7日で消える（[ADR-0083](../adr/0083-release-build-retention-gc-and-build-limits.md)）ため、作業の直後に片付けられるのはEnvironmentごと消す場合だけである

### ツールの探し方の比較（2026-12-13）

**条件。** Kindスタックと`claude-sonnet-5-5`。指示は上の`task.txt`のまま。アダプタの前に計測用のstdio中継（コミットしていない）を置き、クライアントに見せるツールだけを変えた。サーバーのコードは変えていない。トークンは、ログインだけをHydraの管理APIで承認し、同意画面と発行は実物を使って実行ごとに取得した。シナリオは各案1回。

| 案 | 見せたツール（大きさ） | 最初の要求のトークン | 入力トークンの合計 | 定価換算の費用 | ツール呼び出し（エラー） | 経過時間 | 手順1〜3 |
|---|---|---|---|---|---|---|---|
| 全件（現状） | 190（190KB） | 73,992 | 約137万 | $0.26 | 24（6） | 178秒 | 成功 |
| 有効なサービスだけ | 175（171KB） | 66,798 | 約148万 | $0.28 | 25（5） | 231秒 | 成功 |
| 接続先を分ける（coreとdelivery） | 119（113KB） | 44,387 | 約76万 | $0.18 | 19（3） | 162秒 | 成功 |
| 検索の入口（`search_tools`と`call_tool`） | 3 | 4,733 | 約55万 | $0.29 | 30（3） | 195秒 | 成功 |
| 参考: クライアント側のツール検索（全件） | 190 | 8,139 | 約54万 | $0.24 | 23（4） | 190秒 | 成功 |

- 手順4と5はどの案でも同じ理由（ブラウザ向けログインが無い、削除の確認が取り消される）で満たせない。
- 検索の入口は8回検索し、結果は合計約78KBで以後の文脈に残った。入力トークンの合計は全件の約4割だが、**費用は今回いちばん高かった**（検索結果は実行中にキャッシュへ書き込むため、最初からある一覧を読むより高い）。引数を誤った呼び出しは無かった。
- 検索は語の一致で点を付けて8件の定義をそのまま返す簡易な作り。実装の費用は検索の当たり方と返し方で変わる。
- 接続先の分け方（coreとdelivery）は、シナリオに必要なものを知ったうえで選んだ。実際の利用者は作業の前に選ぶ。
- 費用はキャッシュの状態で変わり、各案1回なので、差は参考にとどめる。
- 「有効なサービスだけ」は、このProject（13サービスが有効）では約1割しか減らない。application、build、release、config、workloadobs、registryだけのProjectを想定すると99ツール・98KB（大きさのみの試算）。
- 各案1回なので、呼び出し回数と時間の差は比較できない（Phase 0は同じ条件で2倍ぶれた）。比べられるのは最初の要求のトークンである。
- 計測していないこと: 接続先を分けた場合の、接続先ごとのログインと同意の回数。検索の入口にした場合の、クライアントの許可設定の扱い。Claude Code以外のクライアント。

### Taskを入れた後の再実行（2026-12-13、4回目）

指示は上の`task.txt`のまま。条件はPhase 0と同じ（`claude-sonnet-5-5`、ツール検索なし）で、`minerva-mcp`のトークンを使い、呼び出しは計測用の中継で記録した。1回のみ。

| | 4回目 |
|---|---|
| ツール呼び出し（エラー） | 24（2）。うち`wait_for_resource`が5 |
| 経過時間 | 246秒 |
| 最初の要求のトークン | 75,860 |
| 入力トークン（キャッシュの読み書きを含む） | 約159万 |
| 出力トークン | 約6,800 |
| 定価換算の費用 | $0.58 |
| 成功した手順 | (1)(2)(3)。(4)は不可、(5)は期限任せ |

- **サーバーの説明だけでTaskを使った。** 2時間の期限でTaskを作り、Environmentをその中に作った。最後に`close_task`を呼び、確認が自動で取り消されると、再試行せず、期限で消えることを報告した。
- 片付けは、実行後に人の側（確認用のスクリプト）で`CloseTask`を呼んで確かめた。期限の到来による削除は、この回では待っていない（以前の「Taskの確認」で確認済み）。
- **レジストリのリポジトリは残る。** ビルドがProjectに作るもので、Taskでは消えない（2段階目）。削除は、イメージを使うワークロードがある間は拒否される。
- 作った直後のEnvironmentを`wait_for_resource`で待ち、50秒が時間切れになった。最初のワークロードを作るまで`AwaitingProvisioning`のままのためで、即座に`BLOCKED`を返すように直した。
- 起動直後のログの問い合わせが1回空を返し、直後の問い合わせでは返った。取り込みの遅れとみられる（未確認）。

## Phase 1: 共通の土台

順序はPhase 0の結果で見直し、待つツールを先にした（2026-12-13決定）。

- [x] 終端状態まで待つツール`wait_for_resource`（1回の上限50秒。共通の状態を持たないリソースとJobの実行は対象外。[設計書](../design/agent-platform-design.md) 4.4）
- [x] MCPの専用audience・同意画面・scope（[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の更新を実装）。AIサービスはツールをプロセス内で動かす形にした
- [x] MCPから`secret_refs`を指定できるようにする（[ADR-0156](../adr/0156-config-reads-secret-values-on-the-users-behalf-over-an-internal-rpc.md)、2026-12-13）
- [x] `ai`の機能のMCP公開: `ai_design_architecture`と`ai_get_ai_usage`を足し、原因分析と構成設計は実行を開始して`wait_for_resource`で待つ形にした。結果はValkeyに1時間置く（[ADR-0159](../adr/0159-ai-analysis-and-design-are-started-and-read-as-runs.md)、2026-12-13）
- [x] Postgresの各データベースの`PUBLIC`の`CONNECT`を取り消す（2026-12-13決定・実装。[ADR-0158](../adr/0158-ephemeral-data-goes-to-valkey-and-shared-instances-separate-each-service.md)）。Kindで、`ai`のロールが`project`と`hydra`に接続できないこと、全サービスの再起動、別namespaceへの新規インストール、PgBouncer（本番の既定で有効）経由の接続を確認した
- [ ] エージェントと、エージェントが作ったアプリが`ai`経由でLLMを呼ぶ機能のADR（鍵と費用。作業場所にキーを置かないことと、中継の論点は[ADR-0168](../adr/0168-llm-keys-are-not-placed-in-workspaces-and-the-relay-is-deferred.md)）
- [x] サーバーの説明（`Instructions`）の追加（テナント向けのみ。`services/mcp-adapter/instructions.go`。2026-12-13にKindで応答を確認）
- [x] ツールの探し方を決める（[ADR-0160](../adr/0160-mcp-tool-discovery-is-left-to-the-client.md)、2026-12-13。サーバーは変えず、クライアントのツール検索に任せる。実装は無い）
- [x] エージェントの識別のADR（2026-12-15、[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)。Hydraの動的クライアント登録は「非対応」ではなく既定で無効だった。minervaの窓口でクライアントを登録し、`client_id`で識別する。Kindで確認）
- [x] ADR-0165の窓口`POST /iam/register`（2026-12-16、Kind確認）。検証は`services/iam/admin/hydralogin/mcp_registration.go`、Traefikの経路は頻度制限（IPごとに1分10回、burst 5）と本文16KiBの上限付き。範囲外の登録は`invalid_client_metadata`か`invalid_redirect_uri`で拒否。Hydraに作られたクライアントは、公開、audienceは`minerva-mcp`のみ、MCPのscopeのみ。loopbackのポートは登録と別でも通ることを確認。メタデータの`registration_endpoint`は2026-12-15に対応済み
- [x] ADR-0165の残り（2026-12-16実装、下の「エージェントのクライアント登録の確認」）。自前クライアント以外の自動承認を止める防御、同意画面の「未確認」表示と戻り先、登録時の記録と利用者あたり20個、掃除役、一覧と削除のRPC・CLI・3言語SDK・Console、固定クライアントの廃止、合算の上限（1分900回・1時間9,000回）
- [x] 実際のMCPクライアントの登録を確かめ、VS Codeが登録できない問題を直す（2026-12-16、下の「実際のMCPクライアントの確認」）
- [ ] VS Codeの画面からの登録・ログインと、Claude Codeの実際のIdPでのログインを確かめる（利用者の操作が要る）。Claude CodeとVS Code以外のクライアントは未確認。VS Codeは、戻り先のURLでの認可に失敗するとデバイス認可を提案するが、登録したクライアントには無いので失敗する（コードの読み取り）
- [x] 作業単位と後片付けのADR（[ADR-0157](../adr/0157-tasks-are-project-service-resources-and-clean-up-what-they-own.md)。APIのリソースにすることは2026-12-13決定。形と「決めていないこと」は提案）
- [x] ADR-0157の1段階目: TaskのAPI（Project Service）とTask所有のEnvironment、期限での削除、SDK・CLI・Console（2026-12-13、下の「Taskの確認」）
- [x] Taskの期限前の通知（2026-12-17決定・実装）。期限の1時間前に、作成者だけへ`task.expiring`を1回送る。期限を決めた時点で残りが1時間以下なら送らない。子Taskにも送り、延長したら新しい期限の前にもう一度送る。下の「期限前の通知の確認」
- [x] Phase 0の指示でエージェントに再実行させ、サーバーの説明だけでTaskを使うかと、片付くかを確かめる（2026-12-13、下の「Taskを入れた後の再実行」）
- [x] ADR-0157の2段階目: Projectに属するリソースの所有の目印と`OnTaskClosed`（対象はBucket、Secret、Topic、Subscription、CustomDomain。IAMのリソースとRegistryのリポジトリは消さないと2026-12-14決定。下の「Task 2段階目の確認」）
- [x] 期限による削除をminerva側で行う仕組み（確認に非対応のクライアントは削除系ツールを使えないため。無人実行のClaude Codeも確認を取り消す。確認を省く権限は足さず、この仕組みで片付ける。2026-12-13決定。Task所有のEnvironmentと、Projectに属する5種類で実装した）
- [x] 作業単位ごとの資格情報（そのTaskが作ったリソースだけを操作できるトークン）は採用しない（2026-12-18、所有者の決定。ADR-0155の決定7を取り下げ。境界はロール・上限・承認・エージェント単位の停止に置く）
- [x] 人のいない実行での認証の方針（2026-12-15、[ADR-0166](../adr/0166-device-authorization-is-unified-on-hydra-native-rfc-8628-and-mcp-uses-it.md)）。人はブラウザなら認可コード、無ければデバイス認可（Hydra標準のRFC 8628に統一）、無人はServiceAccount（`client_credentials`）、中で動くものはWorkload Identity。Hydra v26.2.0の標準デバイス認可は、Kindで承認からトークン発行まで確認した（`aud=minerva-mcp`、`principal_id`、リフレッシュトークン付き。ブラウザでの実ログインは未確認。ADR-0019の「OSSには無い」は誤りだった）
- [x] ADR-0166の実装（2026-12-16、Kind確認、下の「デバイス認可の確認」）: 承認画面（コード入力と、同意画面での確認）、chartの`urls.device`、CLI・SDKを標準へ切り替え、自前の`devicegrant`の削除。CLIは固定クライアント、要求元のIPと時刻は出さない、匿名の窓口は`device_code`を許可しない（所有者の決定）
- [x] MCPがServiceAccountのトークンを受け付ける（2026-12-15決定・実装。SAのクライアントに`minerva-mcp`のaudienceと両scopeを常に許可し、権限はIAMのロールだけで決める。人のscopeは変えない。下の「SAのMCPの確認」）。残る課題は、SAが自分の権限を広げられない範囲（IAMの権限付与系ツール、Phase 3の項目）
- [x] エージェントの即時停止（2026-12-17決定・実装）。単位はエージェント（利用者とMCPクライアントの組）で、MCPクライアントの削除が停止になる。Gatewayは約5秒で拒否し、作ったTaskは閉じる。停止が読めないときは拒否する（[ADR-0169](../adr/0169-removing-an-mcp-client-stops-the-agent.md)、下の「停止の確認」）
- [x] ServiceAccountで動くエージェントの即時停止（取り下げ、2026-12-20）: オーケストレーターは利用者のApplicationで、止めるのは利用者の責務（Applicationの停止、ロールの取り消し、Taskを閉じる）。トークンが最長10分残る点は利用者向けの手順書に書く

- [x] デバイス認可をブラウザ操作で確かめる（2026-12-16、所有者がKindで`minerva`と`minerva-operator`の`auth login`に成功。IdPのログイン画面が出たか、既存のセッションが使われたかは記録していない）

### デバイス認可の確認（2026-12-16、Kind）

`iam-admin`とHydraを入れ替えた。実際の`minerva`のCLIを使い、ログインだけはHydraの管理APIで代行した。入力画面と確認画面は実物を使った。

| 確認 | 結果 |
|---|---|
| `config profiles create --url`と`auth login` | 成功。`aud=minerva-gateway`、利用者の`principal_id`。リフレッシュ後も同じ |
| 確認画面 | アカウント、クライアント名、`user_code`を表示 |
| 拒否 | 画面は「Denied」。CLIは期限（10分）まで待つ |
| 誤った`user_code` | 入力し直せる |
| 途中のURLを別のブラウザで開く | ログインに進めない |
| 窓口に`device_code`を登録する | `invalid_client_metadata`で拒否 |

既存のCLIのプロファイルは古いURLを持つので、`config profiles create`で作り直さないと`auth login`できない（リフレッシュは使える）。

### 実際のMCPクライアントの確認（2026-12-16、Kind）

KindのアダプタはHostヘッダー（`mcp.minerva.example`）で振り分けるので、クライアントが直接使えるURLが無い。Claude Codeは、発見のメタデータを自分に向け直す一時的な中継（コミットしていない）を通した。ログインだけはHydraの管理APIで代行し、同意画面と発行は実物を使った。

| 確認 | 結果 |
|---|---|
| Claude Code 2.1.327の`claude mcp login` | 登録（loopbackの`redirect_uris`、`authorization_code`と`refresh_token`）、同意、トークン発行、接続まで成功 |
| 修正前に、VS Codeと同じ本文で登録 | 拒否。httpsの`vscode.dev`で`invalid_redirect_uri`、`device_code`で`invalid_client_metadata` |
| 修正後に同じ本文で登録 | 201。`device_code`は付かない |
| そのクライアントで`https://vscode.dev/redirect`と、登録と別ポートのloopbackに認可 | どちらもトークンとリフレッシュトークンを発行 |

VS Codeの本文は、手元のVS Code Serverのコードから読んだ。VS Codeは、ウィンドウがリモート（WSLなど）のときloopbackを使わず、`vscode.dev`に戻る。修正は、許可できない値を落として登録し、chartの許可ホストの既定を`vscode.dev`と`insiders.vscode.dev`にした（[ADR-0165](../adr/0165-agents-register-their-own-oauth-clients-through-a-minerva-registration-endpoint.md)の決定3）。VS Codeそのものの操作では確かめていない。

### エージェントのクライアント登録の確認（2026-12-16、Kind）

`iam-admin`、`iam-authz`、`web-console`を入れ替え、IAMの移行Jobを流した。ログインはHydraの管理APIで代わりに承認し、同意画面と発行は実物を使った。

| 確認 | 結果 |
|---|---|
| 登録して同意画面を開く | 「Unverified client」と戻り先のURIを表示 |
| 同意、トークン発行、リフレッシュ | 成功。一覧に出て、最終利用日時が入る |
| MCPのトークンで`ListMcpClients` | 403 |
| 別の利用者が同じクライアントに同意 | 拒否（403） |
| 旧固定クライアント`minerva-mcp`で同意 | 拒否（403） |
| 一覧から削除 | 成功。以後のリフレッシュは`invalid_client`。二度目の削除は404 |
| 削除前に発行したアクセストークン | 期限まで通る（最大10分。ADR-0165のとおり） |
| 21個目のクライアントに同意 | 拒否（403） |
| 未同意25時間・未使用31日のクライアント | `iam-admin`の再起動時の掃除で、DBとHydraから消えた。新しいものは残った |
| 合算の上限を毎分5回に下げ、2つのクライアントから呼ぶ | 6回目が429。CLI/Console側のトークンは数えない。値は確認後に戻した |

Web Consoleの「MCPクライアント」画面は単体テストのみで、ブラウザでは見ていない。

### SAのMCPの確認（2026-12-15、Kind）

`iam-admin`は入れ替えず、Hydraのクライアントを同じ設定にして、実トークンで確かめた（コードの変更は、リクエスト本文のテストで確認）。

| 確認 | 結果 |
|---|---|
| `client_credentials`でaudienceもscopeも指定しない | `aud`も`scp`も空（Gateway向けも、audienceを指定しないと空。既存のSAのトークンは変わらない） |
| `audience=minerva-mcp`、`scope=mcp:write`だけ | アダプタが`insufficient scope`（403）。`mcp:read`も要る |
| 両scopeを指定 | `initialize`、`tools/list`（226件）が通る |
| ロール無しで`project_list_environments` | `PermissionDenied` |
| `project.environment.reader`を付けて同じ呼び出し | 成功。`project_create_environment`は`PermissionDenied` |
| `audience=minerva-gateway`のトークン | 変わらず通る |

2026-12-16の権限付与の制限（下の「権限付与の確認」）は`minerva-mcp`のトークンが対象。SAは`minerva-gateway`向けのトークンも取れるので、権限付与のロールを持つSAは、Gatewayを直接呼べば付与できる。SAは制限しないと決定（2026-12-16。付与のロールをSAに与えるのは人の操作で、自分が持たない権限は付けられない）。

認可の40秒のキャッシュのため、ロールを付けた後の反映に少し待つ。検証用のSAとロールの付与は削除した。既存のSAのクライアントは、新しい設定になっていない（作り直しが要る。リリース前なので移行は書かない）。

### Taskの確認（2026-12-13、Kind）

CLIで実行した。MCP経由の呼び出しと、監査の記録は、Kindでは確かめていない（単体テストのみ）。

| 確認 | 結果 |
|---|---|
| 期限（5分）: DatabaseとKVを持つTask所有のEnvironment | 期限の約20秒後にTaskが`Closed`。EnvironmentとNamespaceが消えた |
| 削除保護のあるDatabaseを持つTaskを閉じる | `DeletionBlocked`で理由を表示。Databaseは残った |
| 保護を外して閉じ直す | すぐ再試行して`Closed` |
| Taskの無い既存のEnvironment | 残り、中のPodも動いたまま |

- [x] 片付けの失敗の理由を、利用者向けの短い文にする（2026-12-13。内部の呼び出し順を除き、拒否したサービスの理由だけを出す）
- [x] `DELETING`のまま人の対応が要る状態（Taskの`DeletionBlocked`、Projectの`AwaitingOperator`）を、`Blocked`の判定（3言語のSDK、Web Console、`wait_for_resource`で共通）に含める（2026-12-13決定・実装。固定データは`sdk/testdata/blocked.json`）。`CloseTask`の呼び直しは、前の理由を消す
- [x] Task APIをKindのWeb Consoleで目視確認する（2026-12-13。一覧と`Deletion blocked`の理由を確認。一覧の余白の欠けを直した）

2026-12-13の追加の確認（Kind、MCP経由）: 削除保護のあるDatabaseを持つTaskを閉じると、`wait_for_resource`は約12秒で`BLOCKED`と理由を返した。保護を外して閉じ直すと`Closed`まで進んだ。作った直後のEnvironmentには即座に`BLOCKED`を返す。

### Task 2段階目の確認（2026-12-14、Kind）

MCPとGatewayで実行した。Taskの`CloseTask`で確かめ、期限の到来は待っていない（掃除役の経路は同じ）。

| 確認 | 結果 |
|---|---|
| `task_id`付きのTopic、Subscription、Bucket、Secret、CustomDomain | Taskを閉じると削除された。BucketとSecretは猶予期間の扱い |
| `task_id`の無いTopic、Bucket、Secret | 残った |
| Taskが所有しないSubscriptionが付いたTopic | `DeletionBlocked`で理由を表示。Subscriptionを消して閉じ直すと`Closed` |
| 存在しないTaskの`task_id` | `FailedPrecondition`で拒否 |

### 期限前の通知の確認（2026-12-17、Kind）

`project-admin`を入れ替え、移行のJobを実行した。Kindでは`project-admin`の通知の送信が設定されていなかったので、Kindの値に送信先を足し、`notification-worker`が受け付けるnamespaceに`project`を足した（Projectの作成などの通知も、Kindではこれまで送られていなかった）。

| 確認 | 結果 |
|---|---|
| 期限が3610秒のTask | 約10秒後に、作成者に`task.expiring`が届く |
| 期限が30分のTask | 届かない |
| 届いたTaskを`extend`する | 新しい期限で2件目が届く |

### 停止の確認（2026-12-17、Kind）

`iam-admin`、`iam-authz`、`iam-nodeagent`、`project-admin`、`workload-auth`を入れ替え、IAMの移行Jobを流した。専用のProject（確認後に削除）で、同じ利用者の2つのMCPクライアントからTaskを作り、片方に環境を持たせて、そのクライアントを削除した。

| 確認 | 結果 |
|---|---|
| 削除したクライアントのGatewayの呼び出し | 5.1秒後に403。本文は「作業をやめて利用者に知らせる」 |
| 同じトークンでMCPアダプタ経由 | 同じ文が`PermissionDenied`としてエージェントに返る |
| 関数の認証の経路（`workload-auth`を直接呼ぶ） | 削除前は200、30秒後に403。別のクライアントは200のまま |
| 削除後のリフレッシュ | `invalid_client` |
| 別のクライアントとConsoleのトークン | 200のまま。Taskは`Active`のまま |
| 削除したクライアントのTask | 約10秒で`Closed`、所有していたEnvironmentは消えた |
| Valkeyと`iam-authz`の再起動後 | 同じトークンは403のまま |

停止の一覧が読めないときの503は、単体テストのみで確かめた。公開URL（Traefik経由）の関数の呼び出し、作業場所を持つTask、CLI・Consoleの画面からの削除は、Kindでは確かめていない。

## Phase 2: 作業場所

- [x] スパイク: gVisor上のexecとファイル転送、起動時間、リソース（2026-12-13、[スパイク結果](../spikes/agent-workspace-spike-results.md)）
- [x] スパイク: [kubernetes-sigs/agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox)をKindで評価する（同上。起動、停止、期限は使える。APIはbeta、execのAPIは無い、既定のNetworkPolicyは外向きを許可する）
- [x] マルチクラスタ（ADR-0097）で、ワークロードクラスタの作業場所へのexecとファイル転送の経路を確かめる（2026-12-13、2台のKindの間で確認。実環境の経路は未確認。[スパイク結果](../spikes/agent-workspace-spike-results.md)の「実装前の追加の確認」）
- [x] 作業場所のADRと設計書（2026-12-13、[ADR-0161](../adr/0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)、[workspace-design.md](../design/workspace-design.md)。exec、通信は既定で拒否し選べばインターネット許可、新しい`workspace`サービス、ファイルは残さない、agent-sandboxは使わない）
- [x] 作業場所の未決定を決める（2026-12-13、ADR-0161の決定6〜8）: 固定の一覧とProjectのRegistryのイメージ、監査にはコマンドの行まで（出力は残さない）、期限と大きさは設計書の値
- [x] 作業場所の実装（[workspace-design.md](../design/workspace-design.md) 10章の順序1〜5、2026-12-13）。`workspace-admin`、proto、3言語のSDK、CLI、MCP、Console（一覧と削除のみ）、計量、監査、Helm、Kindスタック。確認は下の「作業場所の確認」
- [x] 外向き通信の許可を、CiliumのFQDN指定のポリシーで実現できるか確かめる（2026-12-13、同上。許可していない宛先への接続は止まるが、同じCDNの別のホストには`Host`の書き換えで届く。厳密な制限には中継が要る）
- [x] 手元のコードの受け渡し（`tarball`ソースの対応を含む）（署名付きURL、2026-12-14決定・実装。[ADR-0164](../adr/0164-local-source-is-uploaded-through-a-presigned-url-to-a-build-system-bucket.md)、下の「手元のコードの受け渡しの確認」）

### 手元のコードの受け渡しの確認（2026-12-14、Kind）

| 確認 | 結果 |
|---|---|
| インラインに収まらないディレクトリ（22ファイル以上、約200KB）を`functions deploy --upload-dir`で反映し、呼び出す | ビルドと版の作成が成功し、200。`.env`はイメージに入らない |
| MCPの`build_create_source_upload`のURLへ`curl`で送る | 200 |
| 宣言より長い内容を送る | 403 |
| 同じ長さの別の内容に差し替える | 送信は200。ビルドは`fetch`で`does not match the sha256`で失敗 |
| 他のProjectを指す参照 | `InvalidArgument` |
| URLを持つSecret | 取得の後は残らない |

Kindでは`functions invoke`が443に接続できないため、呼び出しは8443の転送で確かめた。

### 作業場所の確認（2026-12-13、Kind）

- 通った: サービス無効時の拒否、有効化、作成と`Ready`（`wait`）、exec（非root、gVisor、終了コード、時間切れ）、ファイルの書き読み（4MiBのハッシュ一致、超過と`..`の拒否）、出力の256KiB切り詰め、バックグラウンド実行、ServiceAccountトークン無し
- 通信: `NONE`はDNS、外部IP、APIサーバーに届かない。`INTERNET`は公開インターネットに出られ、Traefik、他の作業場所、APIサーバー、メタデータに届かない
- 権限: ロール無しは全て拒否、`workspace.operator`は作成と実行ができ`INTERNET`は拒否
- admission: `workspace-admin`のSAは`ws-`以外のPodへexecできず、`attach`と`portforward`も不可。`ws-`のPodは他者が作れず、ラベルも変えられない
- 失敗と片付け: `sh`の無いイメージは`Failed`（`StartError`）、期限切れと`Environment`の削除で消える
- 監査: コマンドの行と終了コードを記録し、出力は記録しない
- 見つけて直した: 30秒を超えるコマンドが、SDK（3言語）とMCP adapterの呼び出し期限（30秒）で失敗した
- 未確認: ProjectのRegistryのイメージからの起動、マルチクラスタでの`workspace-admin`からのexec、`internetUser`を付けた主体での`INTERNET`作成（Project作成者では確認した）

## Phase 3: サービスごとの修正

- [x] ファイル保存の手段を決める（2026-12-17決定・実装。256KiBまでのオブジェクトをStorage ServiceのRPCで読み書きし、MCPに公開する。[ADR-0167](../adr/0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)、下の「ファイル保存の確認」）
- [x] `InvokeFunction`をMCPに公開する（2026-12-14決定・実装。`workload-auth`は`mcp:write`のトークンを関数の経路だけで受け付ける。[ADR-0113](../adr/0113-function-invoke-rpc-calls-public-endpoint-with-forwarded-caller-token.md)の追記）
- [x] 通知の宛先の6件はMCPに公開しない（2026-12-14決定）。宛先はProjectの通知を外部のURLやメールへ送る設定で、悪意ある指示を受けたエージェントが情報を外へ出す経路になる
- [x] `request_id`を持つべき作成系RPCを洗い出す（2026-12-13、下の「`request_id`の洗い出し」）
- [x] `request_id`を足して実装する。対象は優先が高い4つ（`RunJob`、`PublishMessage`、`TriggerBuild`、`DeployFunction`）に決定した（2026-12-13実装。仕組みと覚えている期間は[設計書](../design/agent-platform-design.md) 4.7、下の「`request_id`の確認」）
- [x] 共通の状態が無いサービスの扱いを決める（2026-12-15決定。KVは既に待てた。ConfigとSecretは同期で書くため状態を足さない。`services/mcp-adapter/wait_coverage_test.go`で固定）
- [x] IAMの権限付与系ツールを、エージェントにどこまで許すか決める（2026-12-16決定: 許さない）
  - [x] 前提の確認で見つけた抜けを直す（2026-12-16、Kind確認）: `ApproveAccessRequest`はRoleBindingを作るのに、承認者がそのロールの権限を持つことを見ていなかった。`CreateRoleBinding`と同じ検査（IMP-24）を通す。`iam.rolebinding.admin`だけのSAがOperatorの`iam.role.admin`の申請を承認すると403、Project作成者の承認は成功した
  - [x] ServiceAccountの長期の鍵は、MCPのトークンでは発行も更新もさせない（2026-12-16決定・実装、[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の更新）。`RotateServiceAccountKey`はツールから外し、`CreateServiceAccount`は`skip_client_credentials=true`だけを受け付ける。KindでMCPのトークンから、鍵の更新と鍵つきの作成が403、鍵なしの作成が200。`ai`サービスがプロセス内で呼べるのは読み取り専用のツールだけなので、この経路からも発行できない
  - [x] `RotateWebhookSecret`もMCPツールから外す（2026-12-16決定・実装）。DatabaseとKVのパスワードを返すツールは残すと決定。KindでMCPのトークンからの呼び出しが403
  - [x] 権限を与える6つのRPC（IAM Adminの5つと`OrganizationService/AddMember`）をMCPツールから外す（2026-12-16決定・実装、[ADR-0034](../adr/0034-mcp-adapter-streamable-http-oauth-resource-server.md)の更新、下の「権限付与の確認」）。読み取りと取り消しは残す
- [ ] エージェント単位の上限と費用（Projectのクォータ、Metering）
- [x] Web Consoleに作業の監督のうち、進行状況と停止を足す（2026-12-17決定・実装）。Taskの詳細画面に、所有するEnvironment（中のApplication、Job、Function、Database、KV、作業場所を含む）、Projectに属する5種類、子Taskと、それぞれの状態を出す。停止は、本人が自分のMCPクライアントで作ったTaskだけに出し、MCPクライアントの削除（[ADR-0169](../adr/0169-removing-an-mcp-client-stops-the-agent.md)）を使う。下の「Console監督の確認」
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** Web Consoleに承認を足す（2026-12-17実装）。Projectの「承認」画面で、依頼の一覧、承認（確認ダイアログ付き）、却下。下の「人の承認の確認」
- [x] エージェントが公開したアプリを、利用者がブラウザで確認する方法を決める（CLIのローカル中継`minerva applications proxy`、2026-12-14決定・実装。[ADR-0163](../adr/0163-signed-in-applications-are-opened-in-a-browser-through-a-local-cli-proxy.md)）
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** 人の承認が要る操作を決め、状態をminerva側に持つ仕組みを作る（2026-12-17決定・実装。ADR-0170（取り下げ済み）、下の「人の承認の確認」）。所有者の決定: 最初の対象は認証なし公開、承認は対象の変更権限を持つ人（MCPのトークンは不可）、依頼は24時間で失効、公開は指定の期間（既定24時間、最長7日）で認証ありに戻る
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** 認証なし公開以外に、人の承認を必須にする操作を決める（2026-12-18決定、ADR-0172（取り下げ済み））。Releaseの昇格・巻き戻しと、EnvironmentとApplicationの削除。呼び出したエージェント自身のTaskが所有するEnvironmentの中は承認不要。承認時にサーバーが実行する
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** ADR-0172の実装（1段階目: Releaseの昇格・巻き戻し。2026-12-18実装、Kind確認は下の「Releaseの承認の確認」）。`ApprovalAction`に`PROMOTE_RELEASE`・`ROLLBACK_RELEASE`、対象は`release_id`（`approval_requests`は`action`ごとに`duration_seconds`の有無をCHECKで固定）。Project Serviceに`CheckEnvironmentOwnedByAgent`（呼び出し元`release`）、Release Serviceに`ReleasePlatformService`（`PromoteRelease`/`RollbackRelease`、呼び出し元`project`、release-adminの内部リスナー:8100）。MCPの昇格・巻き戻しは、呼び出したエージェント自身のTaskが所有するEnvironmentでなければ`FAILED_PRECONDITION`（所有を確かめられなければ`UNAVAILABLE`、`RELEASE_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR`未設定なら常に拒否）。承認者・依頼者の権限は`release.releases.write`。承認時に実行できない（Releaseが昇格・巻き戻し不可）依頼は取り消し。Traefik（本番・ローカル）、chart（`releasePlatformAddr`・`projectPlatformAdminAddr`）、`.env.example`、CLI（`--promote-release`/`--rollback-release`）、Console（承認一覧）、MCP案内文、RPC一覧を更新。SDKは要求型をそのまま渡すので変更なし
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** ADR-0172の実装（2段階目: EnvironmentとApplicationの削除。2026-12-18実装、Kind確認は下の「削除の承認の確認」）。`ApprovalAction`に`DELETE_ENVIRONMENT`（対象は`environment_id`、target_kind `environment`）・`DELETE_APPLICATION`（`application_id`）。承認者・依頼者の権限は`project.environment.delete`・`application.applications.delete`。MCPの`DeleteEnvironment`はProject Service自身が、`DeleteApplication`はApplication Serviceが、呼び出したエージェント自身のTaskの所有でなければ`FAILED_PRECONDITION`（所有の確認は`CheckEnvironmentOwnedByAgent`、呼び出し元に`application`を追加。確認できなければ拒否）。承認時、EnvironmentはProject Service自身が削除し、Applicationは新設の`ApplicationPlatformService.DeleteApplication`（呼び出し元`project`）で削除する。共通の判定は`pkg/agentowner`に抜き出しReleaseも使う。`approval_requests`の未決の一意索引に`action`を足した（同じApplicationへの公開と削除の依頼は別）。他の削除の種類は対象外のまま
- [x] **（2026-12-19に取り下げ。[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)）** エージェントには認証なし（`PUBLIC`）の公開を許さない（2026-12-14決定・実装。MCPのトークンでは拒否し、人がCLIかConsoleで切り替える。[ADR-0122](../adr/0122-application-access-auth-iam-or-public-via-forwardauth.md)の追記）
- [x] `DeleteBucket`に削除系の印を付ける（2026-12-14決定・実装。確認の文は、復元できることを示す）

### 権限付与の確認（2026-12-16、Kind）

`iam-authz`と`mcp-adapter`を入れ替えた。テナント向けの`tools/list`は197件で、次の6つは出ない。

| 確認 | 結果 |
|---|---|
| MCPのトークンでGatewayを直接呼ぶ: `CreateRoleBinding`、`UpdateCustomRole`、`AddGroupMember`、`ApproveAccessRequest`、`CreateWorkloadIdentityBinding`、`OrganizationService/AddMember` | すべて403 |
| 第一者のトークン（`web-console`のクライアント）で`CreateRoleBinding` | 成功 |
| MCPのトークンで`DeleteRoleBinding` | 成功 |

### `request_id`の洗い出し（2026-12-13）

テナント向けproto（`*Platform*`を除く）の、読み取り・更新・削除以外のRPCを機械的に列挙し、応答を失って同じ要求を送り直すと何が起きるかをprotoとハンドラ、DBの制約から判断した。実行では確かめていない。洗い出しの時点で`request_id`を持つのは`CreateApplication`だけだった。下の表の「高」の4つは、その後に実装した。

**送り直すと二度実行されるもの（`request_id`の候補）。**

| 優先 | RPC | 二度実行されると |
|---|---|---|
| 高 | `RunJob` | Jobが2回動く。外部への副作用も2回になる |
| 高 | `PublishMessage` | メッセージが2件届く。サーバーは`Nats-Msg-Id`を付けていないので、JetStreamの重複排除は働かない |
| 高 | `TriggerBuild`、`DeployFunction` | ビルドが2回走り、ビルド時間が2回分かかる。Buildに削除のRPCは無い |
| 中 | `CreateRelease` | Releaseが2件できる。作るだけでは展開されない（昇格は別の呼び出し） |
| 中 | `CreateConfigRevision`、`CreateFunctionVersion` | 同じ内容の版が2つできる |
| 中 | `CreateGitCredential` | 同じ資格情報が2つできる。参照するBuildがある間は消せない |
| 中 | `CreateTask` | Taskが2件でき、Environmentを作るTaskと閉じるTaskを取り違える余地がある |
| 中 | `CreateOrganization` | 名前の一意性が無く、2件できる |
| 低 | `TriggerBackup` | 実行中は拒否される。終わった後の送り直しは2回目を取る |
| 低 | `IssueCredentials` | 期限付きの資格情報がもう1つ発行される |
| 低 | `AnalyzeFailure`、`DesignArchitecture` | LLMの呼び出しが2回分かかる |

**二度実行されにくいもの（足さない）。**

- 名前などの一意性で拒否される: `CreateProject`、`CreateEnvironment`、`CreateJob`、`CreateFunction`、`CreateDatabase`、`CreateKVStore`、`CreateBucket`、`CreateTopic`、`CreateSubscription`、`CreateSecret`、`CreateCustomDomain`、`CreateServiceAccount`、`CreateGroup`、`CreateCustomRole`、`CreateRoleBinding`、`CreateWorkloadIdentityBinding`。ただし利用者は`AlreadyExists`から元のリソースを探し直す必要がある
- 対象と状態を指定する操作（送り直しても同じ状態を求める。RPCごとの動作は確かめていない）: `Start`／`Stop`／`Suspend`／`Resume`／`Enable`／`Disable`、`Restore`、`Undelete`、`Activate`、`Promote`、`Rollback`、`CloseTask`、`AddMember`、`AddGroupMember`
- 資格情報の作り直し（`Rotate*`）は、送り直すともう一度作り直す。前の値を読んだ利用側は読み直しが要る

`request_id`はMCPだけでなくCLIとSDKの再試行にも効く。足す場合は3言語のSDKを同じ変更で直す。

### `request_id`の確認（2026-12-13、Kind）

専用のProjectを作り、現在のソースのCLIで同じ呼び出しを繰り返した。MCP経由の呼び出しは確かめていない（ツールの定義に`request_id`があることは、生成したツール一覧で確認した）。

| 呼び出し | 結果 |
|---|---|
| `TriggerBuild`を同じ`request_id`で2回、別の値で1回 | 同じ値は同じBuild。Buildは2件 |
| `DeployFunction`（インラインのソース）を同じ値で2回、別の値で1回 | 同じ値は同じ`build_id` |
| `RunJob`を同じ値で開始の前後と終了待ちの後に繰り返し、別の値で1回 | 同じ値は同じ実行。実行は2件 |
| `PublishMessage`を同じ値で2回、別の値と指定なしで1回ずつ | 同じ値は同じシーケンス。メッセージは3件 |

- `RunJob`は最初、内部エラーになった。`application-admin`は`batch/v1`のJobを`list`できるが`get`できないためで、一覧で探すように直した（単体テストの偽のクライアントでは出なかった）。

### 安全な変更（Phase 0で決めた優先順位の1番目）

- [x] 同時の変更: etagを持つ9種類の更新でetagを必須にする（2026-12-14決定・実装。[設計書](../design/agent-platform-design.md) 4.8）。CLIは読んでから送り、競合なら読み直す。Web Consoleも読んだetagを送る
- [x] 実行前の確認（`validate_only`）は足さないと決定（2026-12-14）
- [x] etagを持たない更新の扱いを決める（2026-12-14決定・実装。テナント向けの`update_mask`を持つ`Update*`の残り7件もetag必須にした。[設計書](../design/agent-platform-design.md) 4.8）。オンとオフを指定する操作は対象外

### 呼び出しの頻度の上限（Phase 0で決めた優先順位の2番目）

- [x] MCPクライアントのトークンの要求を、利用者と`client_id`の組ごとに1分300回・1時間3,000回までにする（2026-12-14決定・実装。[ADR-0162](../adr/0162-mcp-calls-are-rate-limited-per-user-and-client-in-forwardauth.md)）。ForwardAuthが数え、Valkeyが応答しない間は通す
- [x] 上限の値を、代表シナリオの再実行で見直す（2026-12-14、値は変えない。下の「継続的な評価と案内」の実測は、1分の最大が31回、1回の実行が最大50回。上限の約10分の1である。同じ利用者のエージェントが2つ以上、待ちを続けると1時間3,000回に届きうる。待ち1件は1分に最大約30回）
- [x] エージェント単位の上限（2026-12-16実装。`client_id`ごとの上限はADR-0162のままエージェント単位になり、利用者あたり全クライアント合算の1分900回・1時間9,000回を足した）

2026-12-14の確認（Kind、`iam-authz`だけを入れ替え、MCPのトークンで`project_list_projects`を繰り返した）。

| 確認 | 結果 |
|---|---|
| アダプタ経由で320回 | 300回成功し、301回目から`ResourceExhausted`と待つ秒数。拒否はValkeyの回数に含まれない（両方の窓が300のまま） |
| 同じトークンでGatewayを直接呼ぶ（Connect） | 429、`Retry-After`、同じ文面 |
| 上限中の`wait_for_resource` | 同じエラーを返す |
| 同じ利用者のCLI（Gatewayのトークン） | 上限中も成功する |
| Valkeyを0台にする | 320回すべて成功し（1回あたり約200ms）、警告のログが出る。戻すと上限が再び効く |

`wait_for_resource`で長く待つ実行と、エージェントによる代表シナリオは、上限を入れた状態では実行していない。

### 作業の記録の保存期間と秘密（Phase 0で決めた優先順位の3番目）

- [x] 閉じたTaskは90日で削除し、中身は監査に送らない（2026-12-14決定・実装。[設計書](../design/agent-platform-design.md) 7.1）
- [x] 秘密の混入は、ツールの説明で防ぐ（2026-12-14決定）。作業場所のコマンドには記載済みで、Taskの説明に足した

### 継続的な評価と案内（Phase 0で決めた優先順位の4番目）

- [x] 代表シナリオを1コマンドで実行して数値を出す（2026-12-14決定・実装。[`scripts/agent-eval`](../../scripts/agent-eval/README.md)。定期実行はしない）
- [x] 外部のエージェントへの案内は、MCPの利用ガイドの更新だけにする（2026-12-14決定・実装。[mcp-guide.md](../guides/mcp-guide.md)。「URL以外の設定は不要」と「IAM・Project・Auditだけ」の古い記述も直した）

2026-12-14の実行（Kind、`claude-sonnet-5-5`、ツール検索なし）。指示は上の`task.txt`と同じで、Environmentの名前だけが実行ごとに違う。

| | 1回目 | 2回目 |
|---|---|---|
| ツール呼び出し（エラー） | 26（5）。うち待ち6 | 19（2）。うち待ち3 |
| Gatewayへの要求（1分の最大） | 50（31） | 47（30） |
| 経過時間 | 128秒 | 112秒 |
| 最初の要求のトークン | 80,047 | 80,040 |
| 入力／出力トークン | 約186万／約8,900 | 約138万／約6,200 |
| 定価換算の費用（キャッシュの状態で変わる） | $0.65 | $0.26 |
| 成功した手順 | (1)。(2)はビルドまで | (1)(2)(3) |
| Environmentの後片付け | 期限任せ | 期限任せ |

- 1回目のデプロイの失敗は、Kind環境の不具合（ノードの`/etc/hosts`から`registry-admin`が消えていた）で、直してから2回目を実行した。
- 1回目の結果の保存はPub/SubのTopicを作った。TopicはProjectに属するのでTaskでは消えず、手で削除した（2段階目の対象）。2回目はEnvironment内のConfigを選んだ。
- 2回とも、Environment作成直後の作成系が`Unavailable`になり、再試行で通った。コンテナのポートは8080を推測した。
- 手順4は引き続き満たせない（ブラウザ向けのログインが無い）。手順5の削除は確認が取り消され、再試行せず期限を報告した。
- 最初の要求は、4回目（75,860）から約4千トークン増えた。作業場所のツールなどを足したためとみられる（未確認）。
- [x] `bytes`の引数（`pub_sub_publish_message`の`data`など）に平文を渡したときのエラーが、base64にすることを示さない（1回目。`invalid value for bytes field data`。迷わない）→ 2026-12-14修正。引数のスキーマに`contentEncoding: base64`を付け、エラーにも書く

2026-12-16の実行（同じ指示、1回）。(1)(2)(3)が成功し、(4)は`applications proxy`のコマンドを報告した。ツール呼び出し21（エラー3、うち待ち4）、Gatewayへの要求46（1分の最大29）、112秒、最初の要求81,911トークン、入力約158万、出力約6,700、$0.59。(5)の削除は確認が取り消され、Taskの期限に任せた。実行前に、Kindのノードの`/etc/hosts`に`registry-admin`の行を足した。

2026-12-14の確認（Kind、`minerva-mcp`のトークンでMCP経由）。`DeleteBucket`は削除系と表示される。Application・Functionの作成と更新の`PUBLIC`指定は`PermissionDenied`。インラインでデプロイした認証ありの関数は、`function_invoke_function`が200を返す。関数の公開URLは、変更の同意があるトークンで200、読み取りだけのトークンで401。読み取りだけの接続には`function_invoke_function`が出ない。KindではInvokeFunctionが無効だったため、chartに`admin.config.invokeCASecret`を足して有効にした。

### 複数エージェントの並列実行（2026-12-15、Kind、`claude-sonnet-5-5`）

[`scripts/agent-eval/parallel.py`](../../scripts/agent-eval/README.md)で、3体のエージェントを同時に動かした。人（オーケストレーター）が親Taskを作り、各エージェントが子Task（`parent_task_id`）とEnvironmentを作って`applications/hello`をデプロイし、結果を保存する（`task-parallel.txt`）。削除は指示せず、親Taskを閉じて片付ける。3体とも同じ利用者・同じ`client_id`のトークンを使う。

| | 1回目 | 2回目 |
|---|---|---|
| デプロイ完了（Releaseが稼働） | 0/3（`ImagePullFailed`） | 3/3 |
| ログで起動を確認 | 0/3 | 2/3 |
| 結果の保存 | 3/3 | 3/3 |
| Gatewayへの要求（1分の最大、上限に達した数） | 152（85、0） | 148（85、0） |
| 親Taskを閉じてから子TaskとEnvironmentが消えるまで | 27秒、残り無し | 22秒、残り無し |
| 費用（3体の合計） | $1.79 | $0.83 |

- 1回目の失敗は、Kindのノードの`/etc/hosts`から`registry-admin`が消えていたため（`stack.sh`の`post_install_registry_admin`と同じ行を2ノードに足して2回目を実行）。並列が原因ではない。
- 共有の上限（ADR-0162）には余裕がある。1体で約28回/分なので、全員が動き続ければ約10体で300回/分に達する計算（この時点では未測定。上限はその後エージェントごとになった。下の「10体の並列実行」）。
- 競合は起きなかった。リソース名は担当ごとに分けた。Topicの名前はProject内で一意なので、同じ名前を付けると衝突する。
- 子Taskは3つとも親の下にでき、親を閉じると子とそのEnvironment（中のGit認証情報を含む）が消えた。レジストリのイメージのリポジトリが残るかは未確認。
- 失敗した呼び出しは、`git_credential_create_git_credential`が6回中6回、`application_create_application`が6回中1回、いずれもEnvironment作成直後の`Unavailable: environment namespace is not ready`（再試行で通る）。同じ`envensure`の仕組みを使うConfig、KV、Database、Build、Releaseも同じ形で返すが、今回の並列実行では通っていない。
- ログが空のエージェントが1体いた（`ready_replicas`は1）。1体は最初の問い合わせが空で、開始時刻を指定して通った。ログの収集の遅れとみられる（未確認）。
- 保存先の解釈が分かれた（Topic 2体、Config 1体）。比べるなら、シナリオで保存先を指定する。
- 認証ありのアプリなので、HTTPの疎通は確認していない（ブラウザ向けのログインが無いため。手順4と同じ）。
- 未確認: 作業場所を使う並列、同じファイルを直す担当同士の統合、10体前後での上限。

- [x] Environment作成直後の`Unavailable`（Namespace未準備）で、作成系が失敗する。サーバーで待つ案は、10秒で終わらないことがあるため見送り（2026-12-15決定）。`Instructions`に、最初の作成が準備を始めるので約5秒おいて同じ呼び出しを最大6回繰り返すこと、Environment自体を待っても進まないことを書いた。2026-12-16にKindで代表シナリオを1回実行し、最初の作成（Git認証情報）の失敗は1回、再試行1回で通った。エージェントには時間を置く手段が無く、`project_get_environment`への`wait_for_resource`（すぐ返る）を挟んで約5秒後に呼び直した
- [x] 並列版の評価を、作業場所を使う手順と、10体前後の上限の確認に広げる（2026-12-16、下の「10体の並列実行」）
- [x] Kubernetes APIの一時的な失敗で、BuildとWorkspaceの読み取りが`Internal`や`Unavailable`になり、`wait_for_resource`も1回の失敗でエラーを返す（下の「10体の並列実行」で観測）→ 2026-12-16決定・実装。BuildとWorkspaceの`Get`／`List`は一時的な失敗を`Unavailable`で返し、`Internal`は再試行の対象にしない。待ちは一時的な失敗を飛ばす（下の「一時的な失敗の確認」）
- [x] 直接のツール呼び出しは、サーバー側で呼び出しの期限が切れると`Canceled: request cancelled`を返すことがあり、エージェントは「cancelled」を人の拒否と読む → 2026-12-17決定・実装。期限切れは`DeadlineExceeded`（`request deadline exceeded`）で返し、呼び出し側の取り消しは`Canceled`のまま（`connecterr.RequestEnded`。`connecterr.Internal`と権限の確認が使う。下の「期限切れとSDKの待ちの確認」）
- [x] SDKの`poll`は取得の失敗1回で終わり、一時的な失敗を飛ばす`wait_for_resource`と挙動が違う → 2026-12-17決定・実装。3言語とも`Unavailable`と`DeadlineExceeded`は、呼び出し側の期限まで読み直す（[sdk-common-behavior.md](../design/sdk-common-behavior.md) 8章）。期限の無い待ちは、失敗が続いても終わらない

### 10体の並列実行（2026-12-16、Kind、`claude-sonnet-5-5`）

同じ`parallel.py`に作業場所の手順（自分のEnvironmentに作業場所を作り、コマンドの出力を確かめる）を足し、10体で1回実行した。各エージェントは自分のクライアントを持つので、上限はエージェントごとの1分300回と、利用者の合算の1分900回になる。

| 項目 | 結果 |
|---|---|
| デプロイとログの確認 | 10/10 |
| 作業場所でのコマンド実行 | 10/10 |
| 結果の保存 | 評価の判定では7/10。残り3体はSecretの説明欄に書いた（判定の対象外） |
| Gatewayへの要求 | 合計968、1分の最大235、上限に達した数0 |
| 親Taskを閉じてから子TaskとEnvironmentが消えるまで | 24秒、残り無し。実行後、Topic、Bucket、Secretも実行前からのものだけ |
| 1体の時間 | 258〜444秒 |
| 費用（10体の合計） | $3.44 |
| 空きメモリの最小（WSL全体） | 約4.6GB |

- 10件のビルドが重なる間、KindのAPIサーバーが30秒応答しないことがあり（etcdの`took too long`が多数、controller-managerとschedulerが再起動）、BuildとWorkspaceの読み取りが失敗した。エージェントは再試行して通った。単一のKindの限界で、本番の規模は測っていない。
- 作業場所の作成が3回`DeadlineExceeded`になった（再試行で通った。原因は調べていない）。
- 1回目は、開始時にエージェントが同時に登録し、登録窓口のIPごとの上限（1分10回、burst 5）で半分が失敗した。評価のスクリプトを、開始前に順に登録して429なら待つように直した。同じ機器から多数のエージェントが初回の登録を同時に行うと当たる。
- Git認証情報の作成は10体とも`Unavailable`（Namespace未準備）が1回あり、再試行で通った。
- `build_trigger_build`を`application_id`も`destination_repository`も無しで呼んで拒否される失敗が5回あった。エラーの文で直せた。

### 一時的な失敗の確認（2026-12-16、Kind）

`build-admin`、`workspace-admin`、`mcp-adapter`を入れ替え、MCPのトークンで、完了済みのBuildを読んだ。Kindのetcdを止めて失敗を起こした。

| 確認 | 結果 |
|---|---|
| etcdのマニフェストを外して約28秒 | 直接の`get`は30秒で`DeadlineExceeded`。待ちは読み続け、50秒の時間切れで`Unavailable`を返した。`build-admin`が受けたのは、APIサーバーの「時間内に応答できない」（ネットワークのエラーではないので、変更前は`Internal`） |
| etcdのプロセスを約35秒停止（`SIGSTOP`） | 直接の`get`は30秒で`DeadlineExceeded`。待ちは読み続け、37秒で`SETTLED` |
| etcdのプロセスを約12秒停止 | どの呼び出しも遅れただけで成功 |

Workspaceの変更は単体テストのみで確かめた（停止中の`list`は、呼び出しの期限で`Canceled`になった）。作業場所の作成の`DeadlineExceeded`（下の並列実行）は、この変更の対象外で、原因は調べていない。

### 期限切れとSDKの待ちの確認（2026-12-17、Kind）

etcdのプロセスを`SIGSTOP`で止め、`ListWorkspaces`を呼んだ。入れ替えたのは`workspace-admin`と`mcp-adapter`だけで、他のサービスは次の入れ替えで反映される。

| 確認 | 結果 |
|---|---|
| 入れ替え前: `Connect-Timeout-Ms: 5000`でGatewayを呼ぶ | `canceled`、`workspace: request cancelled` |
| 入れ替え後: 同じ呼び出し | `deadline_exceeded`、`workspace: request deadline exceeded` |
| PythonのSDKの`poll_until`（呼び出し期限3秒、etcdを10秒停止） | 2回`DeadlineExceeded`になった後、読み直して成功 |
| `mcp-adapter`も入れ替え、MCPで`workspace_list_workspaces`を直接呼ぶ | `DeadlineExceeded: context deadline exceeded`（30秒。`Canceled`は出ない） |

この変更で、`wait_for_resource`の時間切れの直前にサーバーが先に返す応答が`Canceled`から`DeadlineExceeded`に変わり、`TIMED_OUT`ではなくエラーになり得たので直した（単体テストで確認。Kindでは再現していない）。

GoとTypeScriptのSDKは、共通の固定データ（`sdk/testdata/poll.json`）と単体テストのみで確かめた。

### ファイル保存の確認（2026-12-17、Kind）

`storage-admin`、`iam-authz`、`iam-admin`、`mcp-adapter`を入れ替え、`init-catalog --service-name=storage`で権限を取り込んだ。専用のProjectにバケットを作り、MCPのトークンとCLIで呼んだ（Projectは確認後に削除）。

| 確認 | 結果 |
|---|---|
| `storage_put_object`（`text`と`data`）と`storage_get_object` | 書いた内容が返る。UTF-8は`text`、それ以外は`data` |
| `storage_list_objects`の`prefix`とページ送り | 次のページが取れる |
| 無いキー、`..`を含むキー、256KiB超、中身の指定なし、システムバケットの名前 | `NotFound`、`InvalidArgument`（3件）、`NotFound` |
| 読み取りだけの同意 | 読める。`storage_put_object`は一覧に出ない |
| `minerva buckets objects put|get|list` | 成功 |
| 監査 | `storage.object.put`／`get`にキーと大きさ。中身は無い |
| `claude -p`（`claude-sonnet-5-5`）に「確認結果を後で読めるように保存して」と指示 | 説明文だけで`storage_list_buckets`と`storage_put_object`の2回で保存した（$0.35、1回） |

- 途中のディレクトリ名が`.uploads`か`.versions`で終わるキーは、書けて読めても一覧に出なかったので、3つのRPCで拒否する（SeaweedFSの結合テスト）。
- `storage.objects.*`と`storage.data.*`の両方が要ることは、単体テストで確認した（Kindの利用者は両方を持つ）。
- 代表シナリオ（`scripts/agent-eval`）は実行していない。評価の「保存」の判定には`storage_put_object`を足した。

### Console監督の確認（2026-12-17、Kind）

`web-console`だけを入れ替えた。専用のProject（確認後に削除）で、テスト用のMCPクライアントのトークンから、Taskと、そのTaskが所有するEnvironment（中にApplication）、Bucket、Secret、Topic、子Taskを作り、ブラウザ（Playwright、ログインの段だけHydraの管理APIで承認）で開いた。

| 確認 | 結果 |
|---|---|
| Taskの詳細画面 | 上の6件と、エージェントの名前、「停止」ボタンが出た |
| 有効でないサービスの一覧 | `routing`を問い合わせて`FailedPrecondition`になった。問い合わせないように直し、再確認した |
| 画面から「停止」 | TaskとTaskの子が`Closed`。Environment、Application、Secret、Topicは消え、Bucketは`DeletionRequested`（猶予の間は復元できる） |
| 閉じたTask | 「停止」などの操作は出ない。期限の表示が残っていたので消した |

閉じたTaskにも子Taskの行は残る（90日で削除）。停止の後のエージェントの欄は、名前が引けないので`client_id`になる。

- 未確認: 日本語の表示、`DeletionBlocked`の再試行（単体テストのみ）、Function・Job・Database・KV・作業場所・Subscription・CustomDomainを所有するTask（単体テストと型のみ）。
- 一覧は各サービスの全件を読んで`task_id`で絞る。Projectのリソースが多いと重くなる。開いている間は10秒ごと、片付け中は3秒ごとに読み直す。

### 人の承認の確認（2026-12-17、Kind）

> 2026-12-19: この機能は[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)で取り下げ、コードを消した。以下は当時のKindでの確認の記録。


`application-admin`、`function`、`project-admin`、`orchestrator`、`iam-authz`、`mcp-adapter`、`web-console`を入れ替え、CRD、`workload-rbac`、DBの移行、`init-catalog --service-name=project`を反映した。稼働中のApplicationとFunctionを使い、MCPとConsoleのトークンはHydraの管理APIでログインだけ代行して取った。

| 確認 | 結果 |
|---|---|
| 承認前の認証なしの呼び出し | 401 |
| MCPのトークンで依頼 | `AwaitingApproval`。同じ対象への2件目は`ALREADY_EXISTS` |
| MCPのトークンで承認・却下 | 403 |
| MCPアダプタ | ツール3件と案内文が出る。`wait_for_resource`は`BLOCKED` |
| 承認（Connect） | 認証なしでApplicationは200。Functionは401ではなく404（認証を通り、関数が`/`に404を返した） |
| 期限（90秒）の後 | どちらも401。CRDは`IAM`に戻り`publicUntil`は消える |
| 二度目の承認 | `FailedPrecondition` |
| 依頼したMCPクライアントを削除してから承認 | `FailedPrecondition`。依頼は`Cancelled` |
| Web Console（Playwright） | 一覧、確認ダイアログ、承認で公開された |
| `minerva project approvals list` | 一覧が出る |

- 最初の実行は、サービス間の許可表がProject Serviceの所有確認を許さず`UNAVAILABLE`になった（単体テストは偽の対象なので出ない）。`VerifyApplicationOwnership`と`VerifyFunctionOwnership`に`project`を足した。
- 未確認: 対象の変更権限が無い人の承認（単体テストのみ。Kindの利用者は1人）、CLIの`request`と`approve`、日本語の画面、マルチクラスタ。

### Releaseの承認の確認（2026-12-18、Kind）

> 2026-12-19: この機能は[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)で取り下げ、コードを消した。以下は当時のKindでの確認の記録。


`project-admin`、`release-admin`、`mcp-adapter`のイメージを入れ替え、`stack.sh up`でchart・Traefikの経路（`release-platform-routers.yml`）を反映した。`approval_requests`のCHECK制約はマイグレーション（000013）を直接編集したので、既存のKindのDBには手で`ALTER TABLE`した（新規のDBでは不要）。MCPとConsoleのトークンはHydraの管理APIでログインだけ代行して取った（`scripts/agent-eval/kind.py`）。

| 確認 | 結果 |
|---|---|
| MCPのトークンで、人が作ったEnvironmentのReleaseを昇格 | `failed_precondition`（本文に`project_create_approval_request`を案内） |
| 人（Consoleのトークン）で同じ昇格 | 200（既に稼働中のReleaseなので変更なし） |
| MCPのトークンで`PROMOTE_RELEASE`を依頼 | `AwaitingApproval`、対象は`release_id` |
| MCPのトークンで承認 | 403 |
| 人が承認 | 200、`Approved`。Project Service→Traefik internal→release-adminの`ReleasePlatformService.PromoteRelease`が通った |
| 同じMCPクライアントのTaskが作ったEnvironmentで昇格 | 承認なしで通過（Releaseがそこに無いので`not_found`＝ガードを越えた） |

- 未確認: `ROLLBACK_RELEASE`の実機（稼働中のReleaseしか無く、Superseded側の巻き戻しは単体テストのみ）、依頼者が変更権限を失った場合、Consoleの画面の目視、承認で実際にReleaseが切り替わること（稼働中のReleaseを昇格したので変化なし）、エージェント（`claude -p`）が案内文だけで依頼して待てるか。

### 削除の承認の確認（2026-12-18、Kind）

> 2026-12-19: この機能は[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)で取り下げ、コードを消した。以下は当時のKindでの確認の記録。


`project-admin`と`application-admin`のイメージを入れ替えた。`approval_requests`のCHECK制約と未決の一意索引はマイグレーション（000013）を直接編集したので、既存のKindのDBには手で`ALTER TABLE`した。トークンは前節と同じく`scripts/agent-eval/kind.py`でログインだけ代行して取った。

| 確認 | 結果 |
|---|---|
| MCPのトークンで、人が作ったEnvironmentのApplicationを削除 | `failed_precondition`（本文に`project_create_approval_request`を案内） |
| 同じく`DeleteEnvironment` | `failed_precondition` |
| MCPのトークンで`DELETE_APPLICATION`を依頼 → MCPで承認 | `AwaitingApproval` → 403 |
| 人が承認 | 200、Applicationが消えた（`GetApplication`が`not_found`）。Project Service→Traefik internal→application-adminの`ApplicationPlatformService.DeleteApplication`が通った |
| MCPのトークンで`DELETE_ENVIRONMENT`を依頼、同じ対象の2件目 | `AwaitingApproval`、2件目は`already_exists` |
| 人が承認 | 200、Environmentが消えた |
| 同じMCPクライアントのTaskが作ったEnvironmentのApplicationとEnvironmentを削除 | 承認なしで200 |

- 未確認: Consoleの画面の目視、CLI（`--delete-application`・`--delete-environment`）の実機、エージェント（`claude -p`）が案内文だけで依頼して待てるか、依頼者が削除権限を失った場合（Kindの利用者が1人で、MCPクライアントと人が同じ主体のため、別の利用者を作らないと確かめられない）。
- 2026-12-18追記: 中にApplicationが残るEnvironmentの承認削除をKindで確認した。MCPが`DELETE_ENVIRONMENT`を依頼し、人が承認すると200。その後`GetApplication`は`not_found`、`GetEnvironment`は権限確認の403（消えたEnvironmentの権限を引けないため）で、Applicationごと片付いた。

### MCPの特例の削除の確認（2026-12-19、Kind）

[ADR-0175](../adr/0175-services-carry-no-mcp-specific-restrictions-and-safety-comes-from-iam-roles.md)の後、`iam-admin`、`project-admin`、`application-admin`、`release-admin`、`function`、`orchestrator`、`mcp-adapter`を入れ替えた。プロジェクトDBは移行12に戻した（13〜15のファイルを消したため。`approval_requests`、`project_agent_limits`、`tasks.via_mcp`を削除）。MCPのトークンはHydraの管理APIでログインだけ代行して取った。

| 確認 | 結果 |
|---|---|
| オーナーのMCPトークンで`client_secret`付きのServiceAccountを作成 | 200（以前は`PERMISSION_DENIED`） |
| 同じトークンで、Taskが所有しないEnvironmentを削除 | 200（以前は`FAILED_PRECONDITION`で承認が要った） |
| 同じトークンでWebのApplicationを`PUBLIC`へ変更、`IAM`へ戻す | どちらも200（以前は`PERMISSION_DENIED`） |
| 読み取りのロールだけを持つユーザーのMCPトークンで、上の3つ | すべて403。本文は`principal lacks permission …`で、MCP専用の文言ではない |

未確認: Functionの`PUBLIC`（コードはApplicationと同じ形）、`release-admin`の昇格・巻き戻し、Web Console、`caller.ViaMCP`と`X-Minerva-Principal-Mcp`ヘッダーは消した（Kindへの反映はまだ）。

## Phase 4: 自律実行

- [x] LLMのキーを作業場所に置かずに使う方法のADR（2026-12-17、[ADR-0168](../adr/0168-llm-keys-are-not-placed-in-workspaces-and-the-relay-is-deferred.md)）。Envoyのcredential injectorは`x-api-key`に対応する（Kindで確認）。中継は今は作らず、方式は作業場所の中でLLMを呼ぶ場面が決まってから決める
- [ ] 起動条件（PubSub・Notificationとの連携）、実行履歴、複数タスクの並行、エージェント同士の連携（オーケストレーション）とタスク同士の依存関係を持つか、作業場所内でのエージェント実行を検討する

## Phase 5: 並列開発（2026-12-18決定）

目標: このプラットフォームとエージェントで、複数のエージェントが並列に開発できるようにする。最初の題材はminerva自体。課題ごとにTask（期限付き）とEnvironment、作業場所を割り当て、エージェントがブランチで作業し、テストを通して、PRまで出す。

**方針（2026-12-18決定）。**

- エージェントのオーケストレーター（課題の分解、割り当て、レビュー、push、PR作成）は、**利用者がApplicationとして自分のProjectで動かす**（2026-12-20確認）。プラットフォームには入れない。止めるのは利用者の責務で、手段は既にある（Applicationの停止、ServiceAccountのロール取り消し、Taskを閉じてWorkspaceを消す。発行済みのトークンは最長10分残る）。
  - 最小版（課題1件からPRまで）の設計の草案: [agent-orchestrator-design.md](../design/agent-orchestrator-design.md)（2026-12-21）
- エージェントは作業場所の外で動かす（外部型）。人がClaude Codeなどから起動する。LLMの認証と費用は利用者が持ち、作業場所へ秘密を置かない。無人の自動起動と、作業場所の中でのエージェント実行（内蔵型、ADR-0168）は、需要が出てから決める。省リソースの基準（2026-09-09）に沿って、中継は作らない。
- **プラットフォームは言語に依らない仕組みだけを持つ。** 特定の言語専用の機能（Goのキャッシュ機構、npmやPyPIのミラーなど）は作らない。言語ごとの事情（開発用イメージ、環境変数、手順書、スクリプト）は利用者側（minervaの場合はこのリポジトリ）が持つ。ミラーが要るなら、利用者がApplicationとして自分のProjectで動かす。
- 制約は、安全の土台（下記）を除いて、プラットフォーム側で外す。未リリースで互換性は要らない（AGENTS.md）。

実測（2026-12-18、Kind、`medium`）: `python:3.14-slim`の作業場所に、`go.dev`からGo 1.27.4を取得して、`services/project`の`go vet`と`go test`が通った（コールド160秒、CPU 2、メモリ1GiB）。`INTERNET`は`go.dev`とGitHubへ届く。詰まったこと: 固定のイメージ一覧にGoが無い、`git`・`curl`が無い、複数モジュール（`go.work`、`proto/paas`、`sdk/go`）とテスト専用の依存を詰める必要がある、ファイルは1回4MiBまで、`exec`は45秒まで（原因はMCPの呼び出し期限30秒）、書き込み先は`/workspace`相対。

外してよい制約（設計由来）: プランが`small`と`medium`のみ（1 CPU、1Gi、ディスク4Gi）、固定のイメージ一覧、1回4MiBのファイル、45秒の`exec`、`INTERNET`が全開か全閉の二択、Projectあたり10個。

外さない制約（安全の土台）: gVisor、非root、`capabilities.drop: [ALL]`、APIサーバーとメタデータへ届かない拒否、`useInternet`をadminの段に置くこと、作業場所に秘密を置かないこと、承認と停止の仕組み。

外せない制約: 作業場所はDockerを使えない（gVisorの中で入れ子のコンテナは動かない）。`db/...`・`e2e/...`・Kindの確認は、別の経路で行う。

### 5a: プラットフォーム側（言語に依らない）

- [x] ADR-0161の改訂案: [ADR-0173](../adr/0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md)（2026-12-18）に、外す制約と外さない制約を書いた
- [x] `exec`の非同期化（2026-12-18）: `StartExec`／`GetExec`を足した（最大2時間、オフセット指定の読み取り、`wait_seconds`）。状態は作業場所の`/tmp/.minerva/exec/<id>/`に置く。3言語のSDK・CLI（`--timeout`が45秒超で自動的に非同期）・MCP・docsを同じ変更で直した。`ExecCommand`は短いコマンド用に残した（45秒まで）。取り消しは未実装。確認は下の「execの非同期化の確認」
- [x] プランの追加: `large`（4 CPU、8Gi、ディスク20Gi）を足した（2026-12-18、[ADR-0173](../adr/0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md)）。Quotaで上限を管理し、新しい仕組みは足さない。Kindの確認: 既定のQuotaでは`QuotaExceeded`（CPUとephemeral-storage。ディスク20Giは既定の20Giに他のPodの分が足りない）。EnvironmentのQuotaを上げるとPodは4 CPU・8Gi・20Giで作られた。Kindのworkerは他のサービスでメモリが埋まり`Unschedulable`で、`large`の作業場所の実行までは確かめていない（容量の問題）。`medium`の測定は上の実測のとおり通っている
- [x] ProjectのRegistryのイメージからの起動を確かめた（2026-12-18、Kind）。`builds trigger --upload-dir`（buildkit）で`python:3.14-slim`ベースのイメージをProjectのRegistryに作り、`workspaces create --image <registry>/<project>/wsdev@sha256:…`で起動、`exec`で`python`が動いた。固定の一覧にGoは足さない
- [x] 作業場所から、同じEnvironmentの指定したApplicationのポートへ届くようにする（2026-12-19〜20、Kind確認済み）: [ADR-0174](../adr/0174-workspace-reaches-only-named-application-ports-in-its-environment.md)（accepted）。`Workspace.application_access`、権限`useApplication`、egress／ingressのポリシー、CLIの`--application`、Consoleの表示。変えた点と未確認の項目はADRの「実装の状況」
- [x] ソースの受け渡し（2026-12-20）: 共有Volume（RWX）にbareリポジトリを置き、Workspaceが`git clone --shared`でローカルに作業ツリーを作る（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)決定6。clone 5秒、push 3秒）。資格情報はApplicationだけが持つ。Storage経由は作らない。小さい変更は`ws.sh up`でも送れる
- [ ] Gitの認証（2026-12-20に改めた。旧記述の「ADR-0175の方針」は誤記）: pushとPRはオーケストレーター（利用者のApplication）が行う。**当面は、利用者がpush用の資格情報（fine-grained PATかdeploy key）を自分のSecret（[ADR-0153](../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)）で渡し、プラットフォームには何も足さない。** Workspaceには置かない。ブランチの制限は、利用者側のRulesetで`agent/*`に絞る。プラットフォームが短期の書き込みトークンを出す案は、[ADR-0121](../adr/0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md)（読み取りのみ）を変えるため、需要が出てから別ADRで決める。条件は、書き込み専用のGitHub App、明示的なインストール、`application.gitcredentials.write`、1リポジトリ・短い有効期限
- [x] ソースの受け渡しの軽量化（取り下げ、2026-12-20）: イメージへの焼き込みと`git bundle`は、共有Volumeのbareリポジトリで足りるため作らない（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)の代替案2は採らない）
- [x] Volumeのスパイク（[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)の段階2の前提。2026-12-19、Kind、[結果](../spikes/volume-rwx-spike-results.md)）。条件付き: 可視性（10〜14ms）、`rename`・`O_EXCL`・`fsync`、ビルドとテストの所要時間は通った。**gVisorをまたぐ`flock`・`fcntl`は効かない**。普通のNFSは容量を制限できない。`csi-driver-nfs`は使っていない（静的なNFS PV）
- [ ] Volume段階2の残り: 実装・Kind確認・Longhorn RWXの測定は済み（[volume-rwx-implementation-todo.md](./volume-rwx-implementation-todo.md)）。残りは、本番で有効にする基盤の判断（推奨はLonghorn RWX＋`nfsOptions: actimeo=0`）と、`workload`モードの別クラスタへの`PLATFORM_VOLUME_RWX_STORAGE_CLASS`の渡し口
- [x] [ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)の実装（段階1: [volume-implementation-todo.md](./volume-implementation-todo.md)、段階2: [volume-rwx-implementation-todo.md](./volume-rwx-implementation-todo.md)）。どちらも実装済み
- [x] `CreateWorkspace`にソース指定を足す案（取り下げ、2026-12-20）: 共有Volumeのbareリポジトリから`clone --shared`する形にしたため、取得の仕組みは足さない
- [x] Workspaceを複数のTaskで使い回すかの検討（2026-12-19）: 使い回さない。前のタスクのファイル、プロセス、秘密が残ると隔離が崩れ、Taskによる後片付けの保証もなくなる。起動は約1秒なので、作り直しの費用が小さい。速さは、依存入りのイメージと共有キャッシュで解決する。同じTaskの中での再利用は今もできる
- [x] 作業場所の数の上限（Projectあたり10個）の見直し（2026-12-18）: 設定値（`WORKSPACE_ADMIN_MAX_WORKSPACES`、Helmの`config.maxWorkspaces`）のまま、既定は変えない。数を上げてもEnvironmentのQuotaが先に止める（ADR-0173、設計書8章）

### execの非同期化の確認（2026-12-18、Kind）

| 確認 | 結果 |
|---|---|
| `exec --timeout 5m`で70秒のコマンド（10秒ごとに標準出力と標準エラー、終了コード3） | 全行が順に出て、終了コード3を報告。約73秒 |
| `--timeout 46s`で120秒眠るコマンド | 46秒で打ち切られ、`killed: ran past its time limit`（`timed_out`） |
| 700,000バイトの出力 | 256KiBずつ3回に分けて、欠けも重複も無く受け取った |

`python:3.14-slim`の作業場所で確認した。待機のコマンドの確認に`tail`と`date`を足した（既存の3つの固定イメージにはある）。Registryのイメージからの起動は、Build経由（`--upload-dir`）で確認した（5aの項目）。

### 5b: リポジトリ側（利用者の立場。プラットフォームの機能ではない）

- [x] 開発用イメージ（Go、git、buf、envtestのバイナリ入り）のDockerfileと、ProjectのRegistryへの登録手順（2026-12-19、Kind）: [`deploy/images/workspace-dev/Dockerfile`](../../deploy/images/workspace-dev/Dockerfile)と`scripts/workspace-dev/build-image.sh`。確認は下の「開発用イメージと並列開発の道具の確認」
- [x] 手順の道具化（2026-12-19、Kind）: `scripts/workspace-dev/ws.sh`（`up`／`run`／`pull`／`down`）と、手順書[`.claude/skills/workspace-dev/SKILL.md`](../../.claude/skills/workspace-dev/SKILL.md)。パッケージの詰め込みは、依存のzipを全部イメージに焼き込む方式にしたので不要（`go list -deps -test`は使わない）
- [x] 範囲の文書化（2026-12-19）: 手順書の表。回せる: `go vet`／`go build`／`go test`（`pkg/...`と`./services/<svc>/...`）、`buf lint`、envtest（`-run`で絞る）。回せない: `db/...`・`e2e/...`・Kindの確認（Docker）、MinervaのAPIを呼ぶもの（入り口へ届かない）、`web/`（Nodeのイメージが未作成）
- [x] Node/pnpmの開発用イメージと測定（2026-12-19、Kind）: [`deploy/images/workspace-dev-node/Dockerfile`](../../deploy/images/workspace-dev-node/Dockerfile)（`build-image.sh --node`）。確認は下の「Nodeの開発用イメージの確認」
- [x] Pythonの開発用イメージ（2026-12-20、Kind）: [`deploy/images/workspace-dev-python/Dockerfile`](../../deploy/images/workspace-dev-python/Dockerfile)（`build-image.sh --python`、Python 3.12、`uv.lock`のvenvを`/opt/venv`に焼き込む、`git`入り）。`sdk/python`で`ruff check`（ホストと同じ2件）と`PYTHONPATH=src pytest`（174件通過、5件skip）が作業場所で通る。**`mypy`はホストと結果が合わない**（ホストは1件、作業場所は658件。プロジェクトを入れない作りで、生成コード`src/paas`まで検査されるため。`--follow-imports=silent`でも180件）。mypyはホストかCIで回す。**Chromium（Playwright）がgVisorで起動するかは未確認**（公式イメージは3.5GBで、Kindのレジストリは0.8GBのレイヤーでOOMするため、Kindでは載せられない。ブラウザのテスト`pnpm test:ui-mock`は、当面CIのイメージで回す）
- [x] 並列（3体、領域が重ならない場合）（2026-12-19、Kind）: 下の「並列3体の確認」。同じファイルを直す担当同士の統合は、Phase 3の並列実行の「未確認」のまま
- [ ] 調整: 課題の分解、重ならない範囲の割り当て、競合を直す担当、レビュー役（Phase 4の依存関係とオーケストレーション）
- [x] `db/...`のPostgresのテストを作業場所から回す（2026-12-20、Kind）: `MINERVA_TEST_POSTGRES_URL`を指すと`dbtestutil`はコンテナを起こさず、テストごとにデータベースを作って消す。作業場所は`--application`でPostgresのApplication（`USER 70`の自前イメージ、`worker`の内部ポート5432）に届き、`./db/`・`secretrepo`・`auditrepo`・`organizationrepo`が通った。共有のロールを作るマイグレーション（`000010`）は冪等にした。ローカルの`go test -p 3 ./db/...`も、1台のPostgresに向けて全て通った。回せないのは、ValkeyとClickHouseを使うもの（`db/cache`、`db/auditch`、`db/auditchrepo`）。手順は[手順書](../../.claude/skills/workspace-dev/SKILL.md)。`ws.sh`は`WS_CREATE_ARGS`で作成のフラグを足せる
- [ ] 検証の経路: `e2e/...`・Kindの確認の置き場所（専用ランナーか検証用クラスタ）。並列のエージェントが同じKindを取り合わない仕組み
- [x] 結果の返し方（前半、2026-12-19）: 差分を`workspaces read`で取り出して`git apply --index`する（`ws.sh pull`）。4MiBまで
- [ ] 結果の返し方（後半）: 5aの短期トークンでpushし、PR作成までを含める

### 開発用イメージと並列開発の道具の確認（2026-12-19、Kind）

プロジェクト`pg1212b`の`dev`で確認した。作業場所は`medium`、`INTERNET`なし（ネットワークは`none`）。

| 確認 | 結果 |
|---|---|
| `build-image.sh`（buildkit、Registryへpush） | 成功。イメージは`wsdev@sha256:205c9325…`。約13分（初回） |
| `ws.sh up`（作業場所の作成、約6MBのソースをチャンクで送る、ハッシュ照合、baselineのcommit） | 約80秒。baselineのコミットができた |
| `ws.sh run -- go vet ./services/project/...`と`go test ./pkg/rbac/... ./services/project/...` | 通った（ネットワークなし）。コールドで約3.5分 |
| 作業場所でファイルを足し、`ws.sh pull` | ローカルにstagedで適用された |
| envtest: `go test ./apis/paas/v1beta1/ -run TestFunctionCRD_rejectsAnInvalidName` | 通った（43秒）。etcdとkube-apiserverはgVisorの中で起動する。パッケージ全体は、サブテストごとにapiserverを起動する（約7秒ずつ）ため`medium`では10分の既定を超えて失敗した。`-run`で絞るか、`-timeout`を延ばす |

詰まったこと:

- イメージの`apt-get install`は、platformのrootless BuildKitで`dpkg`が失敗する（`libzstd1`を置き換えられない）。`golang`イメージにはgit、curl、tar、gzipがあるので使わない
- 依存のzipと展開済みキャッシュを1レイヤーに入れると約0.8GBになり、KindのSeaweedFSのfilerがメモリ上限（1Gi）でOOMし、`DIGEST_INVALID`でpushが失敗した。zipだけを`file://`のモジュールプロキシとして焼き込み（約0.5GB）、約180MBごとのレイヤーに分けると通った。展開は作業場所の中で、使うモジュールだけ
- 手元の古い`minerva`のCLIは、`StartExec`を入れる前のビルドで、45秒を超える`--timeout`を拒否した。作り直す（`go build ./cli/cmd/minerva`）

### ユースケース1（バグを直して確認用に出す）の通し確認（2026-12-19、Kind）

`scripts/agent-eval/run.py --task task-bugfix.txt --local-app tmp/usecase1/app`で、`claude -p`（`claude-sonnet-5-5`）に、手元のGoのログインサービス（小文字化のバグで`alice`が入れない）を、MCPのツールと手元のファイル操作（Bashは`tar`／`curl`などだけ）で直してデプロイさせた。1回、475秒、$1.30、呼び出し40回。

- 通った: Taskと所属Environment、作業場所（`wsdev`のGo入りイメージ）でテストの失敗を確認、直して再実行して成功、`build_create_source_upload`→`curl`→`build_trigger_build`、`access_auth=IAM`のApplication、Releaseのpromote、`RolloutSucceeded`まで
- 私が別に確かめた: `minerva applications proxy`（Kindでは`--connect-address 127.0.0.1:8443 --ca-cert`＝`apps-wildcard-tls`の`ca.crt`が要る）経由で、alice／正しいパスワードは200、誤りは401、bobは200。トークンなしの直接呼び出しは401。**修正はデプロイされたアプリで効いている**
- 確認用URLまでの通し: エージェントは認証ありのアプリを呼べないので、動作確認はテストと起動の成功までで、HTTPの確認は人が`proxy`で行う。ログは、このアプリがログイン時にしか出力しないため空だった
- `workspace_start_exec`が`PermissionDenied`: Kindの`iam-authz`が2026-12-18 19:46起動で、`StartExec`を表に足したコミット（同日23:01）より古かったため。コードの不具合ではない。再デプロイして再確認が要る。エージェントは`nohup`の背景実行で回避した
- `workspace_delete_workspace`は確認が自動で取り消され、作業場所2つは期限まで残った（ユースケース7と同じ制約）。Taskは指示でクローズしなかった
- ハーネス: 手元の`main.go`の編集が許可されず、エージェントはスクラッチパッドのコピーで修正してBuildした（`--permission-mode acceptEdits`を足して直した）
- 片付け: 人が`projects tasks close --yes`でTaskを閉じ、Environment、Application、Releaseが消えた。レジストリのリポジトリ`app-iakqf7k591`はTaskの対象外で、閉じた直後は「使用中のReleaseがある」と拒否され、約20秒後に削除できた
- **再実行（`iam-authz`を再デプロイした後）**: 366秒、$0.86、呼び出し38回。`workspace_start_exec`は通り（3回）、`workspace_get_exec`で結果を読めた。権限エラーの原因がKindのイメージの古さだったことを確認した。手元の`main.go`の編集も通った（`acceptEdits`）。私が`proxy`で確かめた結果は1回目と同じ（alice／正しいパスワードは200、誤りは401、bobは200、トークンなしは401）。片付けも同じ（Taskを閉じるとEnvironmentが消え、リポジトリは約20秒後に消せた）
- 再実行で、エージェントは`wsdev`のGo入りイメージを見つけられず、Debianの作業場所ではaptが通らず（rootでない）、Pythonの作業場所を`INTERNET`付きで作って`urllib`でGoを取得した。外向き通信を選べる権限があるエージェントは、イメージに無い道具を取ってこられる（宛先は絞れない。設計書10章）。Go入りのイメージを、`list_workspace_images`で見つけられる形にする必要がある
- **イメージの見つけ方の修正（2026-12-19）**: `workspace_list_workspace_images`の説明と、サーバーの案内文に、「プラットフォームのイメージにはコンパイラが無い。外向き通信を選ぶ前に、ProjectのRegistryの用意済みイメージを`registry_list_repositories`と`registry_list_tags`で探す（image = prefix + repository:tag）」と書いた（`TestInstructions_PointToPreparedWorkspaceImages`でRED→GREEN）。Kindの`mcp-adapter`を再デプロイして3回目を実行: エージェントは外向き通信なしで`wsdev`のGo入りイメージを探して使い、325秒、$1.00、呼び出し30回で通した。デプロイ後のアプリは私が`proxy`で確認（200／401／200）。残る課題は、タグが`build-bld-…`のままで、Goが入っているかはタグから分からないこと（今回は1つのタグだけが使えた）
- 作業場所のイメージの選び方（上の修正前の記録）: `wsdev`のtagが`build-bld-…`の形で、Goが入っているかはtagから分からず、エージェントは2つ試した。tagの付け方か説明の改善候補

### ユースケース5（イベント処理の試作）の通し確認（2026-12-19、Kind）

`scripts/agent-eval/run.py --task task-event.txt`で、`claude -p`（`claude-sonnet-5-5`、MCPのツールのみ）に、Task、Taskに属するEnvironment・Topic・Subscription、インラインソースのFunction（Pub/Subトリガー）、`request_id`付きの`publish_message`、ログでの確認、結果の保存、Taskのクローズを頼んだ。1回、108秒、$0.57、呼び出し20回。

- 通った: メッセージがTopicからFunctionに届き、Functionのログ（`app`コンテナ）に本文が出た。エージェントの報告だけでなく、`calls.jsonl`のログの結果で確認した
- 詰まった点（想定内）: Environment作成直後の`create_function`は`namespace is not ready`で失敗する。エージェントは数秒後の再実行で通した。ログは、コールドスタートの間は空で、少し後に出た
- `close_task`は、無人実行の確認（elicitation）が自動で取り消され、エージェントは閉じられなかった（ユースケース7の制約どおり。報告には残ったリソースを書き、再試行はしなかった）。Taskは期限（24時間）まで残る。人が`minerva projects tasks close --yes`で閉じると、Topic、Subscriptionが約5秒で消え、Taskは`Deleted / Closed`になった
- Taskの対象外のBucket（結果の保存先）はエージェントが意図して外したもので、人が削除した
- `summarize.steps`の`deploy`は、ユースケース1のApplicationのデプロイを見るため、Functionのデプロイでは`false`になる（実際は成功）。この指示では`steps`を使わず、`calls.jsonl`と`report.md`を読む

### 並列3体の確認（2026-12-19、Kind）

プロジェクト`pg1212b`の`dev`で、`medium`の作業場所3つ（`INTERNET`なし）を同時に作り、領域を分けた課題（`services/project`、`services/organization`、`pkg/rbac`）に、それぞれ新しいテストファイルを足して`go vet`と`go test`を同時に回した。

| 確認 | 結果 |
|---|---|
| `ws.sh up`を3つ同時 | 全部成功、16〜17秒（イメージは取得済み） |
| `go vet`＋`go test`を3つ同時（コールド） | 全部成功。`services/project` 239秒、`services/organization` 198秒、`pkg/rbac` 48秒（単独のコールドは約3.5分で、大きくは遅くなっていない） |
| `ws.sh pull`を3つ順に | 重ならない3つの差分が、衝突なく手元に適用された |
| Kindのworkerの資源 | 3つ分でmemoryのrequestsが約8.9Gi→約11.9Gi（74%）。Quotaで止まらなかった |

同じファイルを直す担当同士の差分の適用（手元のGit、2026-12-19）: 離れた場所の変更は3つとも順に適用できた。同じ行の変更は`git apply --index`が丸ごと失敗し、作業ツリーは変わらない。`--3way`では競合マーカーが入る。`ws.sh pull`は`--3way`なし。

未確認: 同じ関数を別の意味で変える担当同士（意味の衝突）、競合を直す統合役をエージェントにした場合、`large`で3体、`db/...`・`e2e/...`が要る課題。

### ユースケース2〜4の再確認（2026-12-19、Kind）

`scripts/agent-eval/run.py --task task-uc2.txt|task-uc3.txt|task-uc4.txt`で、`claude -p`（`claude-sonnet-5-5`）に頼んだ。プロジェクトは`pg1212b`。

| # | 結果 | 時間 | 費用 | 呼び出し |
|---|---|---|---|---|
| 2 | 手元のコードのtar.gzをアップロードし、Buildして、認証ありでデプロイ（Ready）まで通った。Release・promoteも通った | 170秒 | $0.42 | 15回 |
| 3 | 作業場所（gVisor、UID 65532、資格情報の環境変数なし、ServiceAccountトークンなし、外向き通信は5秒でタイムアウト）。`sleep 50`は`StartExec`／`GetExec`で通った | 80秒 | $0.49 | 14回 |
| 4 | Database（PostgreSQL 17、NANO）とKVを作成、AVAILABLE。Databaseの接続情報の取得まで | 54秒 | $0.16 | 12回 |

- 2: 起動をログで確かめる手順は、ログが空で確認できなかった（このアプリは起動時に何もログに出さない。収集の遅れとは切り分けていない）。エージェントはReady状態とreadinessで代えた（切り分け済み: 起動時と10秒ごとにログを出すアプリで測ると、Pod起動の約10秒後にログが取得でき、起動時の行も見えた。空だった原因はアプリが何も出さなかったことで、収集の遅れではない）。Application作成は、Environment作成直後は`namespace is not ready`で1回失敗し、再実行で通った
- 3: エージェントは`workspace_delete_workspace`を閉じられなかった（無人実行の確認が自動で取り消される。ユースケース7の制約どおり）。作業場所は期限か、人がTaskを閉じると消える。このイメージ（debian slim）にはcurlもwgetも無く、外向き通信は`/dev/tcp`で確かめた
- 4: **KVの値の読み書きはMCPのツールが無く、エージェントにはできない**（接続情報の取得だけ）。作業場所は外向き通信なしで、KVへ届かない。Databaseの作成は`storage_gb`の指定が要る（既定が0でエラー）。`close_task`は無人だと取り消された。人が`minerva projects tasks close --yes`で閉じると、Taskは`Deleted / Closed`、Environmentの名前空間とDatabaseの実体は残らなかった（評価スクリプトが先にEnvironmentを削除していたので、連鎖の確認としては弱い）
- 片付け: 2のTask・`loginsvc`のリポジトリ、3・4のTaskは人が閉じた

### ユースケース6・7の再確認（2026-12-19、Kind）

`scripts/agent-eval/run.py`に、`--read-only`（同意画面で「読み取りだけ」を選ぶ）と`--sa-credentials`（ServiceAccountの`client_credentials`で無人実行。トークンは`audience=minerva-mcp`、`scope=mcp:read mcp:write`、Hydraのクライアント認証は`client_secret_basic`）を足した。指示は`task-uc6.txt`、`task-uc7.txt`。

| # | 結果 | 時間 | 費用 | 呼び出し |
|---|---|---|---|---|
| 6 | 読み取りだけのトークンで、起動時に`ORDERS_DB_URL`が無くて落ちるApplicationを調べ、原因（ログの`fatal: ORDERS_DB_URL is not set`の行、Release・Buildは正常、config revisionが0件）と修正の提案まで報告。変更系のツールは呼ばなかった | 21秒 | $0.17 | 9回 |
| 7 | ServiceAccount（`tactician`ロール）で、Task、Environment、Topic、バケットへの保存まで通った。無人のため片付けは期限に任せた | 14秒 | $0.09 | 7回 |

- 6: 障害の再現は、`tmp/usecase6/app`（`tmp/usecase1/app`の`main`の先頭に必須の環境変数の確認を足したもの）をCLIでデプロイして作った。読み取りだけのトークンの`tools/list`は95件で、書き込み系は`workspace_get_exec`（読み取り）以外に無い。`application_delete_application`を直接呼ぶと`unknown tool`。つまり誤って直そうとする経路自体が出ない。下流の拒否（一覧に無いツールが呼べた場合）は、この確認では試していない
- 7: 期限での片付けは、TTL 5分のTaskとEnvironmentで確認した。期限（03:58:43Z）の約20秒後にTaskは`Deleted / Closed`、Environmentの名前空間は消えた。エージェントが削除を試みた場合の取り消しは、ユースケース3・4で確認済み
- 検証用のServiceAccountとロールの付与、鍵のファイルは削除した。`ServiceAccount`作成のCLI出力のシークレットは1度しか見えないので、`rotate-key`で取り直した

### 同じファイルを直す3体の統合（2026-12-19、Kind）

`scripts/agent-eval/run.py --task task-samefile.txt --local-app tmp/usecase8/base --var agent_name=… --var assignment=…`（`--var`は指示文の`{KEY}`を足す）で、`claude -p`（`claude-sonnet-5-5`）3体に、小さなGoのパッケージ（`calc.go`、`calc_test.go`）を別々の課題で直させた。各自がTaskとEnvironmentと作業場所（Go入りのイメージ、外向き通信なし）を作り、作業場所でテストを通し、直したファイルを手元に書き戻した。A: `Subtract`とテストを末尾に追加（118秒、$0.37、19回）。B: `Multiply`とテストを末尾に追加（113秒、$0.37、18回）。C: `Divide`を`(int, error)`に変え`ErrDivideByZero`を追加、テストを直す（126秒、$0.37、19回）。

- 統合は基準からの3-wayマージ（`git merge-file`）。`calc.go`はAとBの追記が競合、`calc_test.go`はAとBとCの3者が競合した（Cは既存のテストの直後に足したので、末尾の追記と隣り合った）
- 競合範囲が関数の途中（共有する`}`の手前）で切れるため、`--union`で両方を残すと構文エラー（`expected '('`）になる。機械的には解消できない
- 統合役（今回は私）がCの本体にAとBの関数・テストを足して解消すると、`go vet`と5つのテスト（Add、Divide、DivideByZero、Subtract、Multiply）が通った。Cの`Divide`の戻り値の変更は、AとBが`Divide`に触れないので意味の衝突は無かった。意味の衝突（同じ関数を別の意味で変える）の確認は、していない
- 1回目は3体を3秒ずつずらして同時に起動したが、`run.py`が固定ポートのport-forward（Hydra管理、メトリクス）を取り合い、B・Cが途中で`connection refused`になった。同時実行は`parallel.py`（親でトークンを発行する）を使い、`run.py`は1つずつ回す。B・Cは順に再実行した（作業場所は互いに独立で、作業場所の並列は「並列3体の確認」で確認済み）
- Aは、指示の順序と逆に、手元のファイルを先に直してから作業場所に書き込んだ（内容は同じ）。作業場所でのテストは通した

### ユースケース4の再実行（`storage_gb`の説明の修正後、2026-12-19、Kind）

`mcp-adapter`だけを再デプロイして（`make dev-stack-redeploy SVC=mcp-adapter`）、`task-uc4.txt`を再実行した。79秒、$0.49、呼び出し14回。

- 修正の効果: 最初の`create_database`から`storage_gb: 1`が付き、前回の`storage_gb must be at least 1`の失敗は出なかった。呼び出しが2回あるのは、Environment作成直後の`namespace is not ready`を再試行したため（案内どおり）
- 削除保護: Databaseは既定で`deletion_protection=true`で作られる。人がTaskを閉じると、Taskは`Deleting / DeletionBlocked: environment … holds a database with deletion protection: db-…; remove the protection first`で止まり、Environmentは残った（設計どおり。エージェントは気づいたが、無人では閉じられず、保護も自分では外さなかった）。`minerva databases update --deletion-protection=false`で外してから閉じ直すと、`Deleted / Closed`になった
- 評価スクリプトの後始末（`DeleteEnvironment`）が、保護のあるDatabaseで`HTTP 400`のまま落ちていたので、メッセージを出して続けるようにした
- KVの値の読み書きは前回と同じくできない。エージェントは作業場所（外向き通信なし）から接続を試してタイムアウトし、KVのパスワードを渡すのも避けた

### Nodeの開発用イメージの確認（2026-12-19、Kind）

プロジェクト`pg1212b`の`dev`で確認した。作業場所は`medium`、`INTERNET`なし。ソースは`WS_INCLUDE="web sdk/typescript package.json pnpm-lock.yaml pnpm-workspace.yaml biome.json tsconfig.json"`、`WS_EXCLUDE=web/e2e`で送った。

| 確認 | 結果 |
|---|---|
| `build-image.sh --node`（`node:26-bookworm`＋`pnpm fetch`のストアを約150MBずつ分割） | 成功。イメージは`wsdev-node@sha256:7f046f91…`。約8分 |
| `ws.sh up`（Nodeのソース） | 成功（baselineのコミットができた） |
| `pnpm install --offline --frozen-lockfile` | 約20秒（ネットワークなし、372パッケージ） |
| `web/console`の`vitest run --maxWorkers=1` | 124ファイル・1247テストがすべて通った。7分1秒 |

詰まったこと:

- 作業場所のイメージの取得が`failed to authorize … lookup registry-admin.registry.svc.cluster.local … no such host`で`ImagePullFailed`になった。KindのDocker再起動でノードの`/etc/hosts`の`registry-admin`の行が消えていた（`post_install_registry_admin`と同じ行を戻した）。その途中でPodを手で消すと作業場所は`PodLost`で`Failed`になる。作り直す
- 手元にインストール済みの`minerva`が、また`StartExec`より前のビルドだった（`timeout_seconds must be between 1 and 45`）。`go build -o ~/.local/bin/minerva ./cli/cmd/minerva`で入れ直す
- `pnpm`は`corepack`が無い（Node 25以降）ので、`npm i -g pnpm@9.15.0`で入れた

### 対象外・保留（2026-12-18）

- **キャッシュ（対象外）。** 無くても動く（コールドで160秒）。`large`プランと開発用イメージ（依存の焼き込み）を入れた後に、コールドの時間が作業の大半を占めるときに再判断する。候補は、(1) Storageへのキー指定の保存・復元（CIの`cache`と同じ形。PV不要、言語に依存しない）、(2) 名前付きの永続ボリューム（速いが、複数の作業場所からの同時書き込みにRWXが要る。KindにRWXは無く、EnvironmentのQuotaはPVCを0にしている。省リソースの基準にも合わない）。推奨は(1)。(2)は、2026-12-19に[ADR-0176](../adr/0176-volumes-are-environment-resources-owned-by-tasks-and-mounted-into-applications-and-workspaces.md)（accepted）でVolumeとして決めた。キャッシュ用ではなく、Applicationの永続領域とリポジトリの共有が主目的で、スパイクが通るまでは作らない。言語専用のミラーやキャッシュ機構は作らない。
- エージェント単位の費用（Phase 3の対象外）は、外部型では費用が利用者側に残るため、そのまま。内蔵型にするときに見直す。
- 作業場所の中でのエージェント実行（ADR-0168）と、無人の自動起動は、需要が出てから決める。

## 文書とテストの修正

- [x] [ai-service-design.md](../design/ai-service-design.md) 10章と[mcp-adapter-design.md](../design/mcp-adapter-design.md) 6.1の「非破壊の書き込みも`ReadOnlyHint=true`」は古い。現在は`Get`/`List`/`Query`/`Peek`で始まるRPCだけが読み取り専用
- [x] `services/mcp-adapter`のテスト（`listRegisteredToolsWithAudience`）が見るツールは本番と異なる。Registry・Releaseのprotoを読み込まず（9ツール欠け）、テスト用の`widget_*`4ツールを含む。ツール数を測るときは本番と同じprotoを読み込む → 2026-12-13修正。`services/mcp-adapter`が`sdk/go`を読み込むため、テストもアダプタと同じツールを見る
- [x] 運用者用MCPリスナーから内部の呼び出し先（`traefik-internal:8001`）への接続が、Kindで`i/o timeout`になる → 2026-12-13修正。TraefikのNetworkPolicy（`internalFrom`）に`mcp-adapter`が無かった。Kindで`iam_platform_admin_who_am_i`の成功を確認
- [x] scopeで拒否された呼び出しのGatewayの応答は本文の無い403だった → 2026-12-13、理由と次の行動を本文に返すようにした（Kindで確認）
