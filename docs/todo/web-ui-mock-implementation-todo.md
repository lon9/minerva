# Web UI モック（バックエンド無しのUIデバッグ）実装TODO

目的: バックエンド（Postgres/Hydra/各サービス）を起動せずに、`web/console`・`web/operator-console` を dev server だけで動かし、AI（Playwright）と開発者の双方がUIの挙動とデザインを確認できるようにする。

進め方: 各Phaseは先にテストを書く（RED）。互換性維持は不要（pre-release）。web のテストは `run-web-vitest-limited-workers` の手順で `--maxWorkers=2` にして、変更したディレクトリに絞る。実バックエンドを使う既存の `web/e2e` ハーネスは置き換えない（役割が違う）。

## 方針（決定済み）

- スタブは **MSW（Service Worker）** で、アプリ側に置く。`page.route` はPlaywright専用で開発者が使えないため採らない。AIも同じdev serverを `page.goto` するだけにする。
- データは **proto のスキーマから自動生成** する（`protoc-gen-es` 生成物 `web/packages/api-client/src/gen` の `GenService`／`DescMessage` を走査）。フィクスチャを手書きしない。手書きは `overrides` の例外だけ。
- **動的な振る舞い（Create後にListへ反映など）は最初は作らない。** 必要な画面が出たら、そのハンドラだけ opt-in でインメモリ `Map` を足す。ビジネスルール（検証・権限・クォータ）の再現はしない。
- `VITE_MOCK=1` のときだけ有効にし、本番ビルドに混ぜない。
- 認証コードは分岐させず、IdP側（`/.well-known/openid-configuration`・`/oauth2/auth`・`/oauth2/token`）をスタブして本物のログインフローを通す。トークンは localStorage に永続化しない（ADR-0015）ので `storageState` は使えない。

## Phase 0: 確認（スパイク）

- [x] S1: 既製のライブラリを調べる（`gh search repos/code`、npm）。protobuf-es のスキーマからダミー値を生成する既存実装があれば採用し、無ければ自作（reflect API で約100行の見込み） → **決定: 既製品なし（npm/GitHub検索済み）。自作（`packages/mocks/src/generate.ts`）**
- [x] S2: ログインフローのスタブ可否。`/oauth2/auth` はブラウザ遷移なので Service Worker が302を返せない可能性がある。返せない場合は vite の middleware（dev用の小さなモックIdP）で受ける → **決定: vite のdev middleware（`mockPlugin`、`packages/mocks/src/idp.ts`）。SWは使わない。authorize の `nonce` を code に埋め込み、token 側で ID token に載せる**
- [x] S3: `id_token` の検証内容（`nonce`・`iss`・`aud`・署名検証の有無）を `web/packages/auth/src/callback.ts` で確認し、ダミーJWTに必要な claim を決める → **署名(JWKS)・iss(=リクエストのorigin)・aud(=client_id)・nonce・exp を検証している。idp.ts が RS256 で本物の署名をして通す**
- [x] S4: 生成値が UI のクライアント側検証に通るか確認 → **console／operator-console に `buf.validate`・zod は無い。手書きの検証（pattern・regex）は入力フォーム側のみで、生成値はレスポンス側にしか入らないため影響なし。問題が出た画面だけ `overrides` で直す**

## 進捗メモ（2026-11-05）

- 使い方: `pnpm --filter @minerva/web-console dev:mock`（5173）/ `pnpm --filter @minerva/operator-console dev:mock`（5174）。`localhost` でアクセスすること（iss が Host 由来）。
- 本番混入検査: `pnpm --filter @minerva/mocks check:dist`（各 `dist` に `build` 後）。console の dist は混入なしを確認済み。
- 未実施: Phase 5（動的な振る舞い・必要になるまで作らない方針）。S4・2e・6a は完了（6a は網羅テスト＋CI の mocks test で担保）。
- 気づき: 生成文字列の N 衝突は 100〜999 に広げて解消（Operator の usage で重複キー警告が出たため）。Operator の通知ベルが Watch ストリームを開いたままにするので Playwright では `networkidle` を使わない。

## Phase 1: 自動生成ジェネレータ（`web/packages/mocks`・新規パッケージ）

- [x] 1a: パッケージ作成（`pnpm-workspace` への追加、`vitest` 設定、`tsconfig`）
- [x] 1b: テスト先行でジェネレータを書く（`DescMessage` → 値）
  - [x] string は `<fieldName>-N`、`*_id` はUUID、`email`・`hostname` は形式に合わせる
  - [x] enum は 0 以外の最初の値（UNSPECIFIED を避ける）
  - [x] Timestamp は固定日時、repeated は2〜3件、ネストは再帰（深さ上限つき）
  - [x] seed 固定（メソッド名＋フィールドパス）で決定的にする
  - [x] 全サービスの全メソッドの出力が `toJson` → `fromJson` で往復できることを網羅テストで確認
- [x] 1c: リクエストの `*_id` をレスポンスの同名フィールドへエコーする（一覧→詳細の遷移を成立させる） → 実装: `echo.ts`。さらに直近リクエストで見た `*_id` を覚えて他レスポンスにも反映（GetProject の organization_id を URL の Org に揃えないと ProjectScope が NotFound になるため）
- [x] 1d: `overrides`（メソッド名 → 部分上書き）と、状態切り替え（空・エラー・ロード中）の仕組み → `createMockController().override/setState/reset`。ブラウザでは `window.__minervaMock`

## Phase 2: MSW ハンドラとログインのスタブ

- [x] 2a: `GenService` の全メソッドから Connect JSON ハンドラを一括生成する（未実装でも404にせず `unimplemented` を返し、漏れに気づけるようにする） → ストリームRPCは 501 でなく「イベントなしで開いたまま」にした（501だとコンソールエラーになる）
- [x] 2b: IdP スタブ（Phase 0 S2 の結果に従う）。`state`・`nonce` を PKCE の sessionStorage から引いて返す
- [x] 2c: `main.tsx` で `import.meta.env.VITE_MOCK` のときだけ動的 import する。本番ビルドの `dist` に `mockServiceWorker`・モックのコードが含まれないことを検査するテストを足す
- [x] 2d: console で起動確認（`VITE_MOCK=1 pnpm --filter console dev`）。ログインから Org／Project／Environment 一覧まで通す → `pnpm --filter @minerva/web-console dev:mock`（`vite --mode mock`、VITE_MOCK は plugin の define で注入。`.env.*` は gitignore のため）
- [x] 2e: environment-gate の確認 → `tests-mock/smoke.spec.ts` に追加。ログイン後 `window.__minervaMock.setState(ListEnvironments,"empty")` してゲート画面を描画。※ゲートは URL 直指定でも出るため、状態切り替えが効いたことまでは検証していない（ナビのリンク先が no-environment に変わる確認は未実施）

## Phase 3: Playwright（AI）からの利用

- [x] 3a: dev server（`VITE_MOCK=1`）を `webServer` に取る別の Playwright 設定（既存の実スタック用 `web/e2e/playwright.config.ts` とは分ける） → `web/e2e/playwright.mock.config.ts`（テストは `tests-mock/`）
- [x] 3b: ワンコマンド起動（例: `pnpm debug:ui`）と、AI向けの使い方メモ（`web/e2e/README.md` か `docs/`） → ルート `pnpm debug:ui`（両devサーバ）／`pnpm test:ui-mock`（スモーク）。メモは `web/e2e/README.md`
- [x] 3c: モックを使うスモークテスト（主要画面が描画され、コンソールエラーが無い）

## Phase 4: operator-console への展開

- [x] 4a: operator-console に同じ仕組みを適用（ハンドラは共有、`overrides` は別） → ログイン〜描画まで確認。ハンドラ共有、overrides は未作成
- [x] 4b: Operator 専用画面（`web/e2e/tests/support/operator.ts` の `OPERATOR_PAGES`）の描画確認

## Phase 5: 動的な振る舞い（必要になった画面だけ・opt-in）

- [ ] 5a: 型ごとの `Map<id, message>` による Create／List／Delete の最小ストア（ハンドラ単位の opt-in）
- [ ] 5b: タイマーでのステータス遷移（PENDING→READY）。ストリーム RPC（WatchNotifications 等）は必要が出てから

## Phase 6: 運用

- [x] 6a: proto を変えたら `buf generate` 後にモックが追従することの確認（ハンドラは `GenService` から生成するので手直し不要のはず。壊れた場合に気づく網羅テスト＝1bを使う）
- [x] 6b: CI にモックの網羅テストと `dist` 混入検査を載せる → `.github/workflows/ci.yml` の `web-unit` に mocks の typecheck/test、両 console の build、`check:dist` を追加。ローカルで同手順が通ることを確認
- [x] 6c: `AGENTS.md` に「UIデバッグは `pnpm debug:ui`」を一行追記する

## Phase 7: 既存の `web/e2e` テストのモック移行

目的: 実スタック（Postgres/Redis/Hydra/IAM Admin、初回起動は最大15分）を要さない「画面を描画して見るだけ」のテストを、モックの dev server に移す。サーバー側ルールの検証（Owner 自動付与・猶予期限・存在しない ID の NotFound 等）は実スタックに残す。モックにビジネスルールは再現しない（二重実装になるため）。

調査結果（2026-11-05、モックの dev server に対して実測）:

- Operator 12画面・Console の Org/Project 7画面・Env 一覧7画面・詳細5タブ×3種（Application/Function/Database）の axe（WCAG 2.2 AA）は違反0件。キーボードテストも通る。
- **罠**: 生成値のままだと `ListEnabledServices` が既知のサービス名を返さず、Applications/Functions/Databases は「not enabled」画面になる。この画面を検査しても偽陽性になるので、既定値で9サービス（application, build, release, config, function, database, storage, registry, pubsub）を有効にする。
- `page.goto` で再読み込みすると `window.__minervaMock.override` は消える。画面共通の前提は既定値（`defaults`）に持たせる。
- 現状のモックは Create しても一覧に出ない（ServiceAccount 作成後の行数0を確認）。

テスト先行（RED→GREEN）。web のテストは `run-web-vitest-limited-workers` の手順（`--maxWorkers=2`）で変更したディレクトリに絞る。

- [x] 7a: 既定値機構。`createMockController` に `defaults`（`reset()` で消えない・`override` が優先）を足し、`ListEnabledServices` の既定を9サービスにする。`exec-stubs.ts` の `ENABLED_SERVICES` が不要になる
  - [x] RED→GREEN（`defaults.ts`・`createMockController({defaults})`。実装済み）: `handlers.test.ts` に「reset 後も既定値が残る」「override が既定値に優先する」「ListEnabledServices が9サービスを返す」
- [x] 7b: axe・キーボードの移行（`tests-mock/`）→ `support/mock.ts`（`loginToProject`・`envBaseUrl`・`settle`・`expectNoAxeViolations`・`gotoOperatorPage`）と `accessibility.spec.ts`・`operator-accessibility.spec.ts`・`keyboard.spec.ts` を新設、8テスト通過（約2.5分）。偽陽性対策は `settle`（main 表示・「Page not found」無し）＋ IAM 3画面と Env 詳細（Application/Function/Database）で「一覧の行がある」を確認
  - 移行元を削除: `tests/accessibility.spec.ts`、`tests/operator-accessibility.spec.ts`、`tests/execution-screens.spec.ts` の axe 部分（作成ジャーニー2本は 7d まで残る）
  - 注意: `tests/support/operator.ts` の `OPERATOR_PAGES` は tests-mock からも import している
- [x] 7c: 最小の動的ストア（Phase 5a の実体）。先に30分程度のスパイクで規約ベースの汎用化（`Create<X>` のレスポンスを型ごとの `Map<id, message>` に保存、`List` の先頭に足す、`Get` は保存済みなら返す）が成り立つか確認し、成り立たなければハンドラ単位の opt-in（Application・ServiceAccount・RoleBinding）に絞る
  - スコープ外: 検証・権限・Owner 自動付与・猶予期限・存在しない ID の NotFound
  - [x] RED→GREEN（`store.ts`、`handlers.test.ts` に8本）: **スパイク結果: 規約ベースの汎用化が成立**（ハンドラ単位の opt-in は不要）。規約: Create/Get の出力は X 自身か型 X の単一フィールド、List は型 T の repeated、主キーは `<x>_id` か `id`、親スコープは同名の `*_id`。リクエストの同名フィールド（display_name 等）をリソースへ写す。id は Create ごとに randomUUID（生成は seed 固定で全 Create が同 id になるため）。キーは単純メッセージ名（別 package の同名型は衝突する）。empty 状態の List には足さない。
  - RED（元の記述）: Create 後に List の先頭に出る／Get で同じ値が返る／Delete で消える／`reset()` で消える。ストアに無いものは従来の生成値を返す
- [x] 7d: Application 作成テストの移行
  - [x] RED→GREEN: `handlers.test.ts` に「GetWorkloadLogs が台本どおりのログ行を流して終了する」。`defaults.ts` の `defaultStreams`（台本のあるストリームは Connect エンベロープで送って終了、無いものは従来どおり開いたまま）
  - [x] `tests-mock/application-journey.spec.ts` に2本（Application 作成→詳細→ログ／Environment 作成→Application 作成→ログ）。移行元 `tests/execution-screens.spec.ts` を削除
  - 変更点: 2本目は「Project 作成」を省き Environment 作成から始める（Project 作成→Owner 確認は 7f で実スタックに残すため）
  - 注意: `tests/support/exec-stubs.ts` は `visual-environment.spec.ts` がまだ使うので 7e まで残す
- [x] 7e: visual 系の移行 → 案A（Playwright 公式 Docker イメージ `mcr.microsoft.com/playwright:v1.63.0-noble`）で生成。`tests-mock/visual.spec.ts` に3本分（Project・Environment・Operator）を統合、baseline 116枚（Project 7＋Environment 10＋Operator 12 を ライト/ダーク×desktop/mobile）。マスクは無し。旧 `tests/visual*.spec.ts`・`operator-visual.spec.ts`・baseline 120枚・`exec-stubs.ts` を削除
  - 罠1: ホストの `localhost` はコンテナから届かない（`--network=host` でも不可）。dev server もコンテナ内で起動する（リポジトリをマウント、`corepack` で pnpm）
  - 罠2: 待機条件が「main 表示＋スケルトン無し」だけだと、ページ描画前に通過してスケルトンが baseline に写る（Environment 系が不安定になった）。h1 の表示を肯定条件に加えて解消。再生成後、更新なしの2周（24本）が全件通過
  - 罠3: root で実行すると `test-results/` が root 所有になる。`--user` と `--output=/tmp/...` を付ける
  - CI の `web-ui-mock` は同じイメージの `container:` で動かす（ホストのフォント差を避ける）。再生成手順は `web/e2e/README.md`
- [x] 7f: flow 系のうちルール再現を含まないものの移行（7c の後）
  - 移行済み: SA 作成→RoleBinding 作成→ログアウト → `tests-mock/service-account-journey.spec.ts`（通過）。移行元は `tests/console-flow.spec.ts` から削除。Role 名は生成値なので先頭の option を選び、行に表示されることを確認
  - 実スタックに残す: Project 作成→Owner 確認、Project 削除→猶予→復元、共有 URL の ghost 404（前半の再ログイン・正規化は分割して移せるか 7c の後に判断）、Go の e2e
  - operator の Retry/Skip は 7c の後に再検討（任意）
- [x] 7g: 運用の整理（完了）
  - [x] CI: モックの Playwright 用ジョブを `web-unit` とは別に追加（dev server 2台＋Chromium。`web` の変更時のみ）。`web-e2e` は flow 系のみになる
  - [x] `web/e2e/README.md` にテストの棲み分け（モック／実スタック）を書く。`AGENTS.md` を必要なら更新する

リスク: WSL2 のメモリ（dev server 2台＋Chromium＋vitest を同時に動かさない）／7c の汎用化が不成立なら手書きハンドラが増える（スパイクで範囲を絞る）／偽陽性の再発（7b の「一覧の行がある」確認で防ぐ）。

## 未決事項

- Storybook は導入しない（ページ全体の確認はMSWで足りるかを見てから判断）
- 生成値が機械的でデザイン確認に向かない主要画面は、`overrides` で現実的な値（長い名前・日本語）を入れる。対象画面は Phase 2e の確認後に決める
