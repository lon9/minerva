# Web Console ワイヤーフレーム（Phase 0）

[ADR-0124](../adr/0124-web-console-url-scoped-routing-and-vercel-style-ux.md)のURL設計とページ粒度を、主要5画面で確認するためのASCIIワイヤー。見た目の詳細（色・余白）はPhase 1のトークンで決める。ここで見るのは**情報の配置・遷移・URL**。

共通シェル（全画面）:

```
┌──────────────────────────────────────────────────────────────────────────────┐
│ ◆ minerva  Acme ▾ / shop ▾ / production ▾          ⌘K Search   🔔  ☀/☾  EN ▾  (U) │ トップバー
├───────────────┬──────────────────────────────────────────────────────────────┤
│ Overview      │  <PageHeader: タイトル / 説明 / 主アクション>                   │
│ ▾ Compute     │  <タブ（詳細画面のみ。子ルート）>                              │
│   Applications│  ───────────────────────────────────────────────────────────│
│   Functions   │                                                              │
│   Builds      │  <本体>                                                      │
│   Releases    │                                                              │
│ ▸ Data        │                                                              │
│ ▸ Messaging   │                                                              │
│ ▸ Access      │                                                              │
│ ▸ Observability│                                                             │
│ ▸ Settings    │                                                              │
└───────────────┴──────────────────────────────────────────────────────────────┘
```

- `production ▾`で別Environmentを選ぶと、現在の種別の一覧（例 `.../e/<new>/applications`）へ遷移する。`/e/:env`の無い画面（ダッシュボード、IAM等）ではEnvironmentスイッチャーは「All environments」表示。
- 幅が狭いときは左ナビがドロワーになり、トップバーのスイッチャーはパンくずの省略表示になる。

## 1. Projectダッシュボード `/o/:org/p/:project`

```
 shop                                                         [ + New ▾ ]
 Environments: production · staging · dev

 ┌ Applications ─────┐ ┌ Functions ────────┐ ┌ Databases ────────┐ ┌ Usage (this month)┐
 │ 12 running        │ │ 8 active          │ │ 3 healthy         │ │ CPU   ▂▃▅▆ 62%    │
 │ 1 degraded  ⚠     │ │ 0 failing         │ │ 1 backup overdue ⚠│ │ Mem   ▂▂▃▄ 41%    │
 │ 2 suspended       │ │ 1.2k invocations  │ │                   │ │ Quota 62 / 100    │
 └───────────────────┘ └───────────────────┘ └───────────────────┘ └───────────────────┘

 Needs attention                                          Recent activity
 ┌──────────────────────────────────────────────┐        ┌──────────────────────────────┐
 │ ⚠ api (production)  degraded  · View logs →  │        │ alice deployed web  (2m ago) │
 │ ⚠ db-main  backup overdue 26h · View →       │        │ bob created staging (1h ago) │
 └──────────────────────────────────────────────┘        └──────────────────────────────┘
```

- 数字カードは各一覧へのリンク（フィルタをクエリで引き継ぐ。例 `.../applications?status=degraded`）。
- 既存RPCの並列呼び出しで構成する（ADR-0124 Alternatives）。Needs attention・Recent activityは上位N件のみ。

## 2. 一覧 `.../e/:env/applications`

```
 Applications                                              [ + New Application ]
 [🔍 Search…        ]  Status: All ▾   Sort: Updated ▾

 ┌────────────┬───────────┬─────────────┬──────────────┬────────────┬───┐
 │ Name       │ Status    │ Release     │ Replicas     │ Updated    │ ⋯ │
 ├────────────┼───────────┼─────────────┼──────────────┼────────────┼───┤
 │ api        │ ● Running │ v42         │ 3/3          │ 2m ago     │ ⋯ │
 │ web        │ ● Running │ v17         │ 2/2          │ 1h ago     │ ⋯ │
 │ worker     │ ◐ Degraded│ v8          │ 1/2          │ 5m ago     │ ⋯ │
 └────────────┴───────────┴─────────────┴──────────────┴────────────┴───┘
                                              ‹ Prev   1 / 3   Next ›
```

- 行クリックで詳細へ。検索語・Status・Sort・ページ番号はクエリ（`?q=api&status=degraded&sort=updated&page=2`）。
- 空・読み込み中・エラーはDataTable共通（EmptyState + 作成導線 / Skeleton / 再試行付きエラー）。

## 3. 詳細タブ `.../e/:env/applications/:app/{releases|logs|metrics|settings}`

```
 api   ● Running            production · v42 · https://api.example.com ↗   [ Redeploy ] [ ⋯ ]
 ┌──────────┬──────────┬──────┬─────────┬──────────┐
 │ Overview │ Releases │ Logs │ Metrics │ Settings │   ← 各タブは子ルート
 └──────────┴──────────┴──────┴─────────┴──────────┘
 Releases
 ┌─────┬────────────────────┬──────────┬───────────┬──────────┐
 │ v42 │ fix: timeout       │ ● Active │ alice     │ 2m ago   │ [ Rollback… ]
 │ v41 │ feat: add /health  │ Previous │ bob       │ 1d ago   │ [ Promote… ]
 └─────┴────────────────────┴──────────┴───────────┴──────────┘
```

- `settings`タブ: 基本設定（表示名・スケール・リソース）→ 最下段の **Danger zone**（Suspend / Delete）。削除は名前入力確認のConfirmDialog。
- 権限が無い操作は非表示ではなく無効＋理由のTooltip（権限ヒントRPCが入るまでは`permission_denied`をToast表示。web-console-design.md 9章）。

## 4. 作成 `.../e/:env/applications/new`

```
 ← Applications
 New Application

 Source          (•) Git repository   ( ) Container image
 Repository      [ github.com/acme/api            ▾ ]   Branch [ main ▾ ]
 Name            [ api                            ]     URL: api-<id>.example.com
 Display name    [ API                            ]
 ▸ Build settings            ▸ Environment variables            ▸ Resources & scaling
                                                  [ Cancel ]  [ Create Application ]
```

- 長いフォームは`/new`ページ。Name等はFormFieldでインライン検証。作成成功で`applications/:app`（Overview）へ遷移しToast表示。
- 短いもの（Environment作成、バケット作成、メンバー招待等）は同じ一覧画面上のダイアログ。

## 5. ログ `.../e/:env/applications/:app/logs`

```
 Logs
 [🔍 level:error "timeout"      ]  Range: Last 1h ▾  Level: All ▾  [ ⏸ Live ]  [ ⬇ Download ]
 ┌──────────────────────────────────────────────────────────────────────┐
 │ 12:04:11 ERROR  request timeout  path=/v1/orders  dur=30.0s          │
 │ 12:04:09 INFO   GET /health 200                                      │
 │ 12:04:02 WARN   retry 2/3  upstream=db-main                          │
 └──────────────────────────────────────────────────────────────────────┘
```

- 検索語・期間・レベルはクエリ（`?q=…&range=1h&level=error`）。Liveはストリーミング追従、一時停止でスクロール固定。行クリックで展開（JSON整形・コピー）。
- 等幅フォントのCodeBlock/コピー共通コンポーネントを使う。

## レビューで決めたいこと

- ダッシュボードのカード構成（4枚＋Needs attention＋Recent activity）で足りるか
- 左ナビのグループ分け（Compute / Data / Messaging / Access / Observability / Settings）の割り当て
- （決定済み）URLは`<name>-<完全なID>`。ワイヤー内の`api-<id>`等はこの形式
