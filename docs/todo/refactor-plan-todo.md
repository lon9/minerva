# リファクタリング計画 実装TODOリスト

同じ観点（同一ロジックの複数コピー／単一ファイルへの複数関心事の同居）でリポジトリ全体を定期的に再調査し、
**挙動を変えない内部整理のみ**を、リスクが低く確信度が高い（byte-identicalに近い）ものから実施している。
起点はPR #22（`services/iam/admin/connect_platform_admin.go`の分割、`principalpb`・`pkg/svcauth`への集約）。

共通の設計判断:

- 既存の関数名・シグネチャはテストや呼び出し元が参照するので残し、本体だけ共通パッケージへの1行委譲にする
  （型は`type x = pkg.X`のエイリアス）。参照が無いものは直接置換して削除する
- 各サービス固有のセンチネルエラーに紐づくもの（`invalidArgument`・`validateScope`・`validateLabels`・`mapError`等）は共有しない
- 挙動差が見つかったら統合前にユーザー判断を仰ぐ。差を残すほうが安全なら見送る

## 検証方針

AGENTS.mdに従い、全体の`go build|vet|test ./...`は行わず、変更したパッケージ（と共有パッケージの直接のimporter）に
絞って`go build`/`go vet`/`go test`を実行する。Docker依存のテストは環境の可否を先に確認する。
過去のPhaseでは、Docker依存の統合テストは既知のWSL2制約で失敗し「新規の失敗なし」で確認したものがある。

## 完了済み（Phase A〜AC、2026-09-26〜2026-12-20）

| Phase | 内容（集約先） | 完了日 |
|---|---|---|
| A・P-2・L・Z2 | `cmd/*`起動: logger・DBプール設定（`pkg/dbconfig`）・otel interceptor・Valkey・`observability.Start`（Init+flush）・`kubeclient.New`・`newHTTPMux`→`observability.NewServiceMux`・Registry起動3手順→`kubeclient.StartRegistryFromEnv`。audit/notificationの有効無効ログ+shutdown→`pkg/recorderlife` | 09-26〜12-06 |
| B | Hydra dial（7箇所）→`svcauth.DialClient[T]` | 09-26 |
| H・Z1 | env解析→`pkg/envconfig`（`envBoolOrDefault`→`envconfig.Bool`含む） | 10-03・12-06 |
| E・F・I・O・P | 共通ユーティリティ: `apipage.Clamp`・`idfmt`（ULID/DNS-1123/`TruncateUTF8`）・`pagetoken`・`pkg/caller`・`dbquery.Querier`・`ingestreject`・`s3util`・`tokenverify.BearerToken`・`observability.NewInternalMux`・`envensure.NamespaceNotReady`・CLI共通→`cmdutil` | 09-26〜10-10 |
| D | auditlog/platformeventsの非同期バッチ→`pkg/asyncbatch` | 09-26 |
| G・K | `permcheck.Require`・`authztest`・想定外エラー→`connecterr.Internal` | 09-26・10-03 |
| J・Z4 | `svcoperator.TierToProto`・`DescribeCatalog`（17サービス）・`OnProjectServiceEnabled`（9サービス） | 10-03・12-06 |
| Z3 | 監査のActorType判定（18か所）→`pkg/auditlog/auditcaller.ActorType`（2段目の`auditor.record`統合は未着手） | 12-06 |
| X・Z7 | `dbconfig.MigrateWithContext`・`dbconfig.RedactPassword` | 11-03・12-06 |
| Z1 | `followLimiter`→`pkg/keyedlimit` | 12-06 |
| C・M・N・R | ファイル分割: `services/project/connect_server.go`・`application_reconciler.go`・`build_pod.go`・`zot_client.go`・`cmd/{iam,project}-admin`・`services/iam/admin/audit.go`・`orphan_report.go`・`archiver.go` | 09-26〜10-10 |
| S・T | テスト用fake→`auditlogtest`・`platformeventstest`・`cmd/internal/cmdtest`・`cli/pkg/clitest`・`cli-operator/internal/optest`（Tは一部） | 10-10 |
| V | routing/pubsub/aiへの上記共通化の適用漏れ解消 | 11-03 |
| Y | CLI出力末尾→`cmdutil.PrintOutput`（45ファイル、約260行減） | 11-03 |
| U・Z6 | web: 両コンソールのauthページ→`@minerva/auth`、AI資格情報フォーム→`@minerva/shell`の`AiCredentialForm` | 10-10・12-06 |
| Z8 | 500行超のファイルを確認し、分割対象なし | 12-06 |
| AA1 | `pkg/svcauth.GatewayAudience`（24 cmd）・`pkg/authz.DefaultNodeAgentSocketPath`/`DefaultFallbackAddr`（18 cmd） | 12-20 |
| AA2・AA3 | `envconfig.Source`/`From(getenv)`を追加（既存の`os.Getenv`版は委譲）。`envOr`クロージャ19個・`SHUTDOWN_TIMEOUT`解析（18個）・`overrideLimit`を置換 | 12-20 |
| AB0・AB1 | `db/*`の`Migrate`本体→`pkg/dbmigrate`（`Up`・`New().To`）。DSNのパスワード漏れを修正、`metering-admin`も`MigrateWithContext`経由に | 12-20 |
| AB2 | 監査メタデータ組み立て→`auditlog.MetadataJSON` | 12-20 |
| AB3 | `OnProjectDeleted`の応答→`svcoperator.ProjectDeletedResponse`（7サービス） | 12-20 |
| AC1 | console各featureの`ApiClients`再構築（26個、約560行減）→shellの`useApiClients()` | 12-20 |
| AC3 | ADR-0095を実態（chart複製＋同一性テスト）に合わせて改訂。`project-service-implementation-todo.md`の古い記述も修正 | 12-20 |
| AC2 | 使用量の単位換算（`CONVERSIONS`・`DisplayQuantity`・`convertQuantity`、2コピー）→`@minerva/shell`の`usage-units.ts`。metering側の単位定義に追従させる知識のためZ5の例外とした | 12-20 |
| AD1 | `cmd/iam-authz`・`cmd/iam-nodeagent`が`observability.Init`のflushにキャンセル済みctxを渡していた不具合を`observability.Start`（ctx切り離し・5秒）に置換。これで`observability.Init`の直接呼び出しはcmdから無くなった | 12-20 |

検証は各Phaseとも変更パッケージに絞ったbuild/vet/test（Docker依存テストは既知のWSL2制約で失敗したものあり）。
Z1〜Z4・Z7はKind（minerva-dev）へ再デプロイして起動を確認した。Z4の`OnProjectServiceEnabled`は単体テストのみ。

### 挙動の変化（いずれもユーザー判断済み）

- **AD1**: signal終了時、`iam-authz`・`iam-nodeagent`のtrace/metricの最終flushが最大5秒かけて実行されるようになる（従来は即座に失敗）

- **G**: `permcheck.Require`はCheckPermission自体の失敗時、内部エラー文言を返さずログに流す。`project`の`DeleteProject`は空/不正なproject_idでも`PermissionDenied`
- **K**: project/organization/iam-adminの想定外エラーを、ログに出して汎用メッセージを返す形に統一
- **A**: `newPoolConfig`のエラーを`%w`ラップに統一（`pgxpool.ParseConfig`がパスワードをマスクすることを確認済み）
- **V**: notification無効時のログ文言を他サービスと統一
- **X**: iam-admin/notification-adminのctx起因エラーにも`migrate:`が付く（`errors.Is(err, context.Canceled)`は従来どおり真）
- **Z4**: `audit`の`DescribeCatalog`のrolesが空スライスからnilに（ワイヤ上は同じ）
- **Z6**: operator-consoleでもbase_url変更時にAPIキー再入力を必須にする
- **Z7**: audit/notificationのマイグレーションエラーのパスワード伏せ方が強くなる
- **AB0**: 残り8つの`db/*`と`metering-admin`のマイグレーションエラーもZ7と同じ形になり、キーワード形式DSNのパスワードが出なくなる（既存の不具合修正）
- **AA2**: `overrideLimit`の置換で、値の前後の空白を許さなくなる（旧版は`TrimSpace`）

### 実装上の注意（再び触るときのため）

- `pkg/asyncbatch`のqueueは`Config.FIFO`で優先度2レーン（auditlog）と単純FIFO（platformevents）を切り替える。`IsPriority`を常にfalseにするだけではFIFOにならない
- `asyncbatch.Client.Shutdown(ctx, onOwnerCleanup)`のコールバックは、gauge unregister→transport closeの順序を保つため
- `dbconfig.NewPoolConfig`の`maxConns == 0`は「pgxpoolのデフォルトのまま」のセンチネル（audit-writer用）
- `pagetoken.Decode`の`maxMillis`は0で上限なし（auditだけClickHouseのDateTime64上限を渡す）
- `s3util.NewClient`はseaweedfsでは使っていない（RequestChecksumCalculationを設定しない既存挙動を維持するため）
- `pkg/kubeclient/reachability_test.go`のガードテストは`StartRegistryFromEnv`の呼び出しを文字列検査している
- `envconfig`の`getenv`注入版は`From(getenv)`。`config_test.go`が`getenv`を差し替える新しい形のcmdはこちらを使う。エラー文言は呼び出し側で`fmt.Errorf("<cmd>: %w", err)`と包んで一致させている
- `pkg/dbmigrate`はgolang-migrateを持つため`pkg/dbconfig`とは別パッケージ（`dbconfig`に置くと全importerにgolang-migrateが入る）

### 調査方法（再調査するとき）

- cmd: 同一ロジックのコピーをgrepで数える。`dupl`は使えない
- cmd以外のGo: `_test`・生成コードを除いた関数（約7,100）で、空白を正規化した本体のハッシュを関数名ごとに比べる。名前や識別子が違う重複は拾えない
- web・SDK: 手書きコードで空白を正規化した8行の連続が別ファイルにも現れる箇所を数え、多いペアを差分で確かめる。SDKに8行以上の重複は無い
- Helm: chart名を伏せたテンプレートのハッシュを比べる（`serviceaccount.yaml`29個・`scaling.yaml`26個・`_helpers.tpl`11個が同一。複製＋同一性テストが方針）

## 残り・判断待ち（2026-12-20時点で未着手）

- [ ] **Z3の2段目**: `pubsub`・`routing`の`auditor.record`（38行・同一）。各コピーのOutcome・ProjectIDの扱いを先に比較する。
      両者の`auditMetadata`は同一ではない（routingだけ空mapで`""`を返す）ので、`auditor.record`だけを統合する。2コピーのみでZ5の基準とは食い違う
- [ ] **Tの残り**: `pkg/{auditlog,platformevents,asyncbatch}`の`fakeTransport`→`asynctest.FakeTransport[E]`。書き換え量に対して効果が低く、必要時に着手
- **ユーザー判断待ち**:
  - `services/{project,organization}/platform_server.go`が生エラーを`CodeInternal`で返す（呼び出し元が信頼済みのためK対象外とした）
  - `missing required env vars`の書式（`%s`+`strings.Join`が16個、`%v`が5個）。そろえると文言が変わるので判断が無ければ残す
- 作業ブランチ`refactor/cmd-shared-constants-and-helpers`（AA〜ACの8コミット）は未push・PR未作成

## 見送り（再提案しない、理由つき）

- `newAuditRecorder`/`newNotificationRecorder`（W）: 約10行の詰め替え。統合には約20のcmdの`config`型に共通構造体が要り、重複の形を変えるだけ
- `run()`の配線分離（R・P-2・Z2）・`newHTTPMux`の責務統一（A）: 純粋な移動でなくなる。dial・`authz.Dial`・`clusterRouting`の順序はcmdごとに違う
- ServiceOperatorService用の内部listenerの組み立て（約20のcmd）: listener closeの順序とエラー時の後始末がcmdごとに違い、`run()`配線の移動にあたる
- `loadConfig`: 固有フィールドが主
- **AA4** `cmd/internal.Main`（logger→NotifyContext→2回目のCtrl-Cでデフォルトに戻すgoroutine→fatalログ→`os.Exit(1)`）: 持たない7個（`audit-admin`・`audit-writer`・`cluster-verify-probe`・`function-invoker`・`function-trigger-dispatcher`・`notification-admin`・`notification-worker`）の2回目のCtrl-Cの挙動が変わるため、ユーザー判断で見送り（2026-12-20）。fatalログ文言にも差がある
- CLIの`newListCommand`の骨格化（Y）: ジェネリクス化でクロージャが増え読みにくくなる
- 2コピーのみ（Z5と同じ扱い。3つ目が出たら再判断）: Projectをまたぐ一覧`AcrossProjectsLister`（database/function）、registry/storageの`UsageCollector`、CLI kv/secretの`confirm`、
  audit-writer/notification-workerの`serve`、ai/metering-adminの`organizationRoles`、`envPipelineMultiplexOrDefault`、`dialIAMPlatformAdmin`、pubsub/routingの`permissionSpecsAtTier`、application/functionの`requireFreeName`・`validateName`
- 約10行の詰め替え（Wと同じ扱い）: `cmd/*`の`runMigrate`（10個、env名と`db.Migrate`だけが違う）
- 既に共通部品の薄いラッパー: `decodePageToken`、`namespaceReady`（build・release）、`services/{audit,notification}`の`bearerToken`、`recordEvent`（6サービス）、`newServiceOperatorMux`、
  `rotateSecretKey`、両コンソールの`ai-credential-form.tsx`
- proto型ごとのジェネリクス化が要る（Yと同じ扱い）: pubsub/routing/storageの`GetLimits`
- 中身や仕様が違う・サービス固有のセンチネルエラーに紐づく: `fakeClusters`（エラー文言・型が違う）、forwardauthの`bearerToken`（解析仕様が厳密に違う）、
  `mapError`・`invalidArgument`・`validateScope`・`validateLabels`・`OnEnvironmentDeleted`・`normalizeDisplayName`・`connectError`、`phaseToProto`/`statusToProto`（列挙型が別）、routingの`isUUID`、`application`の`OnProjectDeleted`（`UnlinkProject`の後片付け）
- 構造が違うもの: `cmd/notification-admin`の`senderShutdownTimeout`、`cmd/{orchestrator,build-controller,application-webhook}`の独自shutdown、`cmd/mcp-adapter`の起動シーケンス
- 単一責務に収まっているもの: `services/{organization,notification,audit}`の`connect_server.go`等、Z8で確認した500行超のファイル（最大は`hydra_client.go`の762行）
- web: 両コンソールの`audit`一覧・`access-requests`・`ai-credential-panel`/`page`・`notification-bell`・`runtime-config`・`topbar`・`command-items`（API・画面の範囲が違う）、
  console内の似た画面（`database-list`/`kv-list`等。重なりはshadcn系UI部品の並びで、共通化するとpropsが増えるだけ）、`router.tsx`・`main.tsx`・`providers.tsx`
- `scripts/loadtest-seed`の重複: 対象外
