# ADR-0015: Web ConsoleはBFFを介さずSPA単体でPKCEトークンをメモリ保持する

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Web Console（[ADR-0013](0013-react-vite-spa-for-web-console.md)）はHydraに対するOAuth2 Authorization Code + PKCEフローでトークンを取得する（[iam-service-design.md](../design/iam-service-design.md) 3章・7章）。SPAはpublicクライアントであり、取得したトークンをブラウザ側でどう保持するかはXSS耐性とアーキテクチャ複雑性のトレードオフになる。

## Decision

Phase1のWeb Consoleは、Backend for Frontend（BFF）のような追加サーバコンポーネントを導入せず、SPA単体でAuthorization Code + PKCEを完結させ、取得したaccess/refresh tokenはJSのメモリ変数にのみ保持する（localStorage/sessionStorageへの永続化はしない）。詳細は [web-console-design.md](../design/web-console-design.md) 6章を参照。

## Alternatives Considered

### Alternative 1: BFFパターン（httpOnly cookieセッション）
- **Pros**: トークン自体がブラウザJSから触れられないため、XSS発生時でもトークン窃取のリスクが大きく下がる
- **Cons**: トークン交換・保持・リフレッシュを代行する新規サーバコンポーネントが必要になり、Web Console独自のセッション状態とHydraのトークン状態という二重の認証状態管理が発生する
- **Why not**: [iam-service-design.md](../design/iam-service-design.md) 3章は既にbearerトークン + 短命TTL（5〜15分）+ fail-closedを前提にした設計になっている。BFFはこの前提と別軸の防御レイヤーを追加することになり、Phase1でIAM画面のみを提供する段階では運用コストに見合わない（YAGNI）

### Alternative 2: localStorage/sessionStorageへの永続化
- **Pros**: ページリロード後も再ログインなしでセッションを維持できる
- **Cons**: XSS発生時にトークンが恒久的に窃取されうる（メモリ内保持よりリスクが高い）
- **Why not**: [iam-service-design.md](../design/iam-service-design.md) 3章が既に「access token TTLを短くしてXSSやトークン漏洩の露出窓を限定する」方針を取っており、これと矛盾する永続化は採用しない

## Consequences

### Positive
- 追加のサーバコンポーネント（BFF）を運用する必要がなく、Web Console全体を静的ビルド成果物として配信できる（[web-console-design.md](../design/web-console-design.md) 11章）
- IAM Admin/Authzが既に前提としているbearerトークン方式とシンプルに整合する

### Negative
- ページリロードのたびに認可フローの再実行（Hydra側にセッションがあれば体感上は一瞬のリダイレクトで済む想定）が発生する。リロード前に開いていたページへ自動で戻るには、元のパス・PKCE `code_verifier`・`state`・`nonce` を明示的に `sessionStorage`（メモリではない）に一時保存し、コールバック完了後に復元・即削除する実装が必須（[web-console-design.md](../design/web-console-design.md) 5〜6章）。何もしなければ既定のランディングページに戻ってしまう
- BFF/httpOnly cookie案ほどの強固なXSS耐性は持たない
- access token TTLが10分（`deploy/dev/compose/hydra/hydra.yml`）である以上、タブを開いたまま使う管理コンソールではリフレッシュ処理がSPA側の必須実装になる。並列RPCによるrefresh tokenの多重使用を避けるため、single-flightなリフレッシュをConnectインターセプタに実装する必要がある（[web-console-design.md](../design/web-console-design.md) 5.2章）
- トークンをメモリから捨てるだけではHydra側のログインセッションが残り、再アクセス時に無言で再認可される。したがって「ログアウト」は明示的にrevocation + RP-Initiated Logoutを実行する実装が別途必要になる（[web-console-design.md](../design/web-console-design.md) 5.1章）。メモリ保持を選んだこと自体はログアウト機能の代替にならない

### Risks
- XSSへの対策としてはCSP等の別レイヤーの防御と組み合わせる必要があり、本ADR単体でXSSリスクをゼロにするものではない。将来的にこのトレードオフが許容できないと判断された場合はBFF化を再検討し、新しいADRで上書きする
