# ADR-0016: OSS配布・セルフホスト型「パブリッククラウド構築基盤」への位置付け転換に伴うWeb Console方針

**Date**: 2026-09-04
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0013](0013-react-vite-spa-for-web-console.md)策定時点では、Web Consoleは「社内〜利用者向けの管理画面」として設計されていた。しかしminervaは、単一組織が運用する内製PaaSではなく、**オンプレミス基盤を持つ第三者が自分の環境にデプロイし、そこに「パブリッククラウド」相当のサービスを構築するためのOSS**として公開する方針である。この位置付けでは、Web Consoleを使うのは以下の2つの異なる利用者層になる。

- **Platform Operator**: minervaを自分のオンプレミス基盤にデプロイし、そのインスタンス自体を運用する人（IdP設定、クォータ/課金ポリシー、ノード/クラスタ容量、ブランディング等を扱う）
- **Tenant User**: Operatorが構築したインスタンス上でProjectを作り、実際にアプリケーションを動かす人（[web-console-design.md](../design/web-console-design.md) Phase1のIAM画面が対象としているのはこちら）

この違いは[web-console-design.md](../design/web-console-design.md)がこれまで前提にしていなかった軸であり、ナビゲーション構造・デザインシステム・国際化・配布方法に影響する。また、不特定多数の第三者が任意の環境にデプロイして使うOSSであるという性質上、単一の社内ツールでは後回しにできた項目（i18n、ブランディングの差し替え可能性、アクセシビリティ品質）の優先度が上がる。

## Decision

1. **AppShellのナビゲーションはProject scope（Tenant向け）とInstance scope（Operator向け）を将来分離できる構造にする**。Phase1バックエンドはTenant向けIAM機能のみのため、Instance scope側のナビゲーションは実装しない（YAGNI）が、[web-console-design.md](../design/web-console-design.md) 7.2章のAppShell設計はこの2軸を最初から区別した構造にする。
2. **デザインシステムをRadix UI primitives + Tailwind CSSに決定する**（[web-console-design.md](../design/web-console-design.md) 11章で未決定だった項目）。
3. **i18nはPhase1から`react-i18next`ラッパー経由での文字列管理を必須にする**。翻訳リソース自体は英語のみで開始してよいが、コンポーネントへの文字列直書きは規約として禁止する。
4. **プロダクト名・ロゴ・サポートリンク等のブランディング設定は、ビルド時埋め込みではなく配信コンテナのランタイム設定注入で行う**。

## Alternatives Considered

### 項目1: Platform Operator/Tenant Userのナビゲーション分離について

#### Alternative 1a: Phase1では区別せず、Operator向け画面が実装される時点で都度ナビゲーションに追加する
- **Pros**: 今は存在しない画面のための構造を先取りしない、YAGNIに忠実
- **Cons**: Phase1のAppShellが「Projectに属する画面」だけを前提に組まれていると、Instance scopeの画面を後から追加する際にナビゲーション階層自体の作り直しが必要になる（[web-console-design.md](../design/web-console-design.md) 7.2章がProjectスイッチャーを前提に単一階層で設計されているため）
- **Why not**: 画面の実装は後回しでよいが、「Projectに紐づく画面」と「インスタンス全体に紐づく画面」という区分自体はOSSとして公開する時点で既に確定している要件であり、後から気づいて構造を作り直すコストの方が高い

### 項目2: デザインシステム

#### Alternative 2a: Tailwindのみで自前構築を継続
- **Pros**: 追加依存がなく、Phase1のIAM画面程度なら自前実装でも足りる
- **Cons**: OSSとして公開されると、社内ツールと異なり不特定多数のコントリビューターがコンポーネントを追加・修正する。アクセシビリティ（キーボード操作、ARIA属性）を各コンポーネントで都度作り込む前提だと、実装者ごとの品質のばらつきが公開リポジトリの見た目・信頼性に直結する
- **Why not**: OSSインフラ製品としての採用可否は見た目の完成度に影響されやすく、ヘッドレスコンポーネント側でアクセシビリティの基礎を担保できるメリットがコストを上回る

#### Alternative 2b: MUI等のフルコンポーネントライブラリ
- **Pros**: 完成度の高いコンポーネント群がすぐ使える
- **Cons**: 独自デザインテイストを出しにくく、Tailwindとの併用も相性が悪い。OSSプロダクトとしてのブランディング（4での決定）と衝突しやすい
- **Why not**: ヘッドレス（Radix UI）+ Tailwindの組み合わせの方が、見た目のカスタマイズ性とアクセシビリティ基盤の両立という要件に合う

### 項目3: i18n

#### Alternative 3a: 未決定のまま、必要になった時点で対応（現状の11章の状態）
- **Pros**: Phase1のスコープが単純なままで済む
- **Cons**: 文字列をハードコードしたコンポーネントが増えてから抽出する作業は、コンポーネント数に比例してコストが増える。OSSとして不特定多数の地域の運用者・利用者に配布される前提では、後回しにするほど損をする典型的な項目
- **Why not**: ライブラリの実際の翻訳作業自体は後回しでよいが、「文字列を直書きしない」という規約はコストゼロで今から適用できるため今決める

### 項目4: ブランディングのランタイム設定注入

#### Alternative 4a: ビルド時に環境変数で埋め込む（Viteの`import.meta.env`等）
- **Pros**: 実装が単純
- **Cons**: OSSとして配布するDockerイメージ/Helm chartをそのまま使う運用者が、ブランディングを変更するたびにソースからの再ビルドを強いられる
- **Why not**: [web-console-design.md](../design/web-console-design.md) 11章で検討中の配信コンポーネント（静的ビルド成果物を配信する軽量コンテナ）を公式Docker imageとして配布する前提に立つと、コンテナ起動時の設定注入（例: エントリポイントで`config.json`を生成し`index.html`から読み込む）でなければ「ビルドなしで使えるOSS配布物」という条件を満たせない

## Consequences

### Positive
- Instance scope/Project scopeの区別を先に決めておくことで、Platform Operator向け画面（IdP設定、クォータ/課金ポリシー、ノード/クラスタ容量）が実装される際にAppShellの構造を作り直さずに済む
- Radix UI + Tailwindの採用により、アクセシビリティの基礎（キーボード操作・フォーカス管理・ARIA）をコンポーネント自作なしで満たせる。OSSとしての見た目の完成度・コントリビューションのしやすさが上がる
- i18n規約を最初から適用することで、将来の翻訳対応コストが「翻訳リソースを追加するだけ」に抑えられる
- ランタイム設定注入により、運用者は公式配布物（Dockerイメージ/Helm chart）をそのまま使いながらブランディングを変更できる。ソースの再ビルド・独自フォークが不要になる

### Negative
- Radix UIという追加の外部依存が増える（ただしヘッドレスライブラリでありスタイル面の依存は増えない）
- i18n規約の徹底には、レビュー・lintルール（文字列直書き検知）等の運用コストが発生する
- ランタイム設定注入の実装（設定ファイルの生成・読み込み・キャッシュ制御）は、単純な環境変数埋め込みよりコード量が増える

### Risks
- Platform Operator向け画面のバックエンドはPhase1時点で未設計であり、Instance scopeナビゲーションの実際の項目（IdP設定・クォータ・容量等）はバックエンド設計が固まった時点で改めてUI設計が必要になる。本ADRはナビゲーション構造の「区分」のみを決めるものであり、個々の画面設計を確定するものではない
- [ADR-0004](0004-flat-user-project-no-organization.md)はOrganization導入をPhase5相当の将来課題として保留しているが、OSSとして外部の複数組織・チームが同一インスタンスを共有する利用形態が単一組織の内製利用より早く現実化する可能性がある。Organization導入の要否・時期はIAM/RBACのスコープに関わるバックエンド側の決定であり本ADRの管轄外だが、影響が大きいため[web-console-design.md](../design/web-console-design.md) 11章に検討事項として明記する
