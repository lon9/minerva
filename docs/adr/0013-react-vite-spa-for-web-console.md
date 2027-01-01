# ADR-0013: Web ConsoleにReact + TypeScript + Vite製SPAを採用

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 2章のClient Layerには CLI / SDK / Web Console が挙げられているが、フロントエンド側の技術選定はこれまで未決定だった。minervaはオンプレミス基盤上に「パブリッククラウド」を構築するためのOSSとして配布される想定であり、Web Consoleはそのセルフホスト先ごとに運用者・利用者が使う認証必須の管理コンソールである（[ADR-0016](0016-oss-public-cloud-positioning-web-console.md)）。いずれの利用者層向けであっても認証必須のアプリケーションである点は変わらず、公開Webサイトのような検索エンジン最適化（SEO）要件は持たない。

## Decision

Web ConsoleはTypeScript + React + Vite によるクライアントサイドレンダリング（CSR）のSPAとして実装する。詳細は [web-console-design.md](../design/web-console-design.md) 3章を参照。

## Alternatives Considered

### Alternative 1: Next.js（SSR/SSG）
- **Pros**: SSRによる初期表示高速化、ファイルベースルーティング、フルスタックフレームワークとしての機能豊富さ
- **Cons**: SSR実行環境（Node.jsサーバ）の運用が新たに必要になる。認証必須の管理画面ではSEO上のSSRメリットがほぼない
- **Why not**: 本ドキュメント対象は認証が必須の管理コンソールであり、SSRが解決する課題（未認証ユーザー向けの初期表示・SEO）が存在しない。YAGNIの観点からSSR運用コストを避ける

### Alternative 2: Vue / Svelte
- **Pros**: Vueはテンプレート構文の学習コストの低さ、Svelteはビルド時最適化によるバンドルサイズの小ささ
- **Cons**: Connect-RPC（[ADR-0014](0014-connect-rpc-for-browser-api-access.md)）のクライアント（`@connectrpc/connect-web`）自体はフレームワーク非依存でありVue/Svelteでも同様に使えるため、この点はReactを選ぶ決め手にはならない
- **Why not**: 技術的な優劣ではなく、社内での採用実績・参考事例の量・開発者調達のしやすさというチーム側の要因でReactを選ぶ。この判断根拠は技術的な必然性を持たないため、チーム構成が変われば再検討の余地がある

## Consequences

### Positive
- ビルド・開発サーバともにViteの高速なHMRを利用できる
- SSR実行環境（Node.jsサーバ）の運用が不要で、成果物は静的ファイルのみ。Traefik自体は静的ファイルサーバ機能を持たないため、その背後に軽量な静的配信コンテナを1つ置く構成になる（[web-console-design.md](../design/web-console-design.md) 4.1章・11章）

### Negative
- 初期表示は完全にCSRのため、大規模化した場合の初期バンドルサイズ管理が必要になる（Phase1のIAM画面のみでは問題にならない想定）

### Risks
- CSRのSPAはブラウザ上で任意のJSを実行するため、XSSが発生した場合の影響がSSR構成より大きい。トークン保持方針（[ADR-0015](0015-spa-token-storage-without-bff.md)）と合わせ、CSP等の別レイヤーの防御を前提とする
- 将来、公開ランディングページ等SEOが必要な画面が生まれた場合は別プロジェクト（またはNext.js等の追加）として切り出す方針とし、本SPAに混在させない
