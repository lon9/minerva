# ADR-0038: ドキュメントポータルは新規サービスを立てず、既存の2 Web Consoleに未認証で読める公開ルートとして組み込む

**Date**: 2026-09-15
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md)により、API/CLI/MCP/SDKのリファレンスをサーフェスごとに生成する方針は決まったが、生成物をどこでホストし、誰が閲覧できるようにするかは未決定だった。

検討した軸は2つある。

- **軸A(ホスト先)**: (a) 新しい静的ドキュメントサイトを別サービスとして新設するか、(b) 既存の`web/console`(テナント向けSPA)・`web/operator-console`(オペレータ向けSPA、[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)で権限分離のため2アプリに分割済み)にルートとして追加し、新しいデプロイ対象は増やさないか
- **軸B(アクセス制御)**: ドキュメントを既存SPAのログイン後導線の一部にするか、CLIインストール手順のようなアカウント作成前にも必要な内容があることを踏まえ、未ログインでも読める公開ルートにするか

過去の技術選定方針(「使用リソース最小化を前提にコスパ最大化するアーキテクチャを志向」)、および[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md) Alternative 2が「新しいビルドツールチェーンを増やさない」ことを理由に自前プラグインを却下した判断と同じ考え方に立つと、軸Aで新規サービスを増やす理由は薄い。両Consoleは既に`web/packages/ui`(共通UIコンポーネント・デザイントークン)・`web/packages/api-client`(生成済みTSクライアント)を`workspace:*`で共有するpnpmモノレポ構成であり、生成済みドキュメントをもう1つの共有パッケージとして追加するコストは、新サービスを1つ運用するコストよりはるかに小さい。

軸Bについては、[web/console/src/app/router.tsx](../../web/console/src/app/router.tsx)・[web/operator-console/src/app/router.tsx](../../web/operator-console/src/app/router.tsx)を確認したところ、両ルーターは既に`RequireAuth`配下のルートと、その外側にある`/login`・`/auth/callback`・`/logout`という未認証ルートを区別する構造になっている。ドキュメントルートをこの「`RequireAuth`の外側」パターンに合わせるのは、既存の設計に対する自然な拡張である。

## Decision

1. **新しいデプロイ対象は作らない。** ドキュメントポータルは`web/console`と`web/operator-console`それぞれの中に、新しいルート`/docs/*`として組み込む。バックエンドAPIへの問い合わせは行わない完全静的なページとし、[ADR-0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md)の生成物をビルド時にバンドルする。
2. **新しい共有パッケージ`web/packages/docs-content`を追加する。** 既存の`web/packages/ui`・`api-client`と同じ位置付け(`workspace:*`で両Consoleから参照される)。中身は以下の2種類を明確に分離する。
   - `generated/`: [ADR-0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md)の各生成コマンドの出力(Git管理下に置き、生成コマンド実行のたびに上書きされる。手編集しない)
   - `content/`: Getting Started等、生成できない手書きのガイド文書(protoに存在しない説明文なので、[ADR-0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md)の対象外として最初から人手で書く前提)
3. **`/docs/*`ルートは`RequireAuth`の外側に置き、未ログインでも閲覧できる公開ルートにする。** CLIインストール手順・SDKのセットアップ方法はアカウント作成前に必要になりうるため。ドキュメント内で「この機能を使うには対象RoleBindingが必要」等アクセス制御に関する言及自体は問題ないが、ページの閲覧自体はログイン不要にする。
4. **テナント向け(`web/console`)とオペレータ向け(`web/operator-console`)で表示するリファレンスの範囲を分ける。** [ADR-0036](0036-mcp-adapter-tenant-operator-audience-split.md)が確立した`operator_only`フラグ・`Audience`区分をドキュメント側にも適用し、`web/console`の`/docs`はTenant向けRPC/CLIコマンド/MCPツールのみ、`web/operator-console`の`/docs`はOperator向けを含む全体を表示する。生成物自体はTenant/Operator両方を含む1セットとして`docs-content`に含め、表示側(各Consoleのdocsフィーチャー)がaudienceでフィルタする。
5. **見た目は各Consoleの既存デザインをそのまま使う。** ドキュメント専用のUIキットは作らず、`web/packages/ui`のコンポーネント・デザイントークンをdocsフィーチャーでもそのまま利用し、`AppShell`と統一感のある見た目にする。

## Alternatives Considered

### Alternative 1: 新しい静的ドキュメントサイト(mkdocs/docusaurus等)を別サービスとして新設する
- **Pros**: SPAのビルド・認証から完全に分離できる。ドキュメント専用のテーマ機構をフルに使える
- **Cons**: 新しいデプロイ対象・新しいビルドツールチェーン(Python/Node製の別ツール)が増え、省リソース優先の技術選定方針に反する。`web/packages/ui`のデザイントークンとの統一も別途作り込みが必要になる
- **Why not**: 既存のpnpmモノレポ・共有パッケージ機構で同じ目的を達成でき、新サービスを増やす理由がない

### Alternative 2: 既存Consoleのログイン後の1機能としてドキュメントを組み込む(軸B=非公開)
- **Pros**: 認証まわりの実装が既存のRequireAuthパターンのみで完結し、公開ルートの追加考慮が不要
- **Cons**: CLI/SDKのインストール手順など、そもそもアカウントを作る前に必要な情報が読めなくなる。「新規テナントを迎え入れる」導線としてのドキュメントの役割を果たせない
- **Why not**: ユーザーがドキュメントに期待する主要な用途(初回セットアップ)を満たせない

## Consequences

### Positive
- 新しいデプロイ対象・インフラ(Traefikルーティング設定、証明書、監視等)が増えない
- 生成済みドキュメントが各Consoleのビルド成果物に同梱されるため、実行時の外部依存がなく、自己ホスト環境([ADR-0016](0016-oss-public-cloud-positioning-web-console.md)のセルフホスト前提)でも追加設定なしに動作する
- 既存デザインシステムをそのまま使うため、追加のデザイン作業が最小限で済む

### Negative
- `/docs/*`を`RequireAuth`の外側に置くことで、各Consoleのルーター構成に「認証必須のアプリ本体」と「公開ドキュメント」という2つの性質が混在するようになる。`web/packages/docs-content`をコード分割(lazy import)し、アプリ本体のバンドルサイズに影響しないようにする必要がある
- Tenant/Operator向けのaudienceフィルタリングをドキュメント表示側でも実装する必要があり、[ADR-0036](0036-mcp-adapter-tenant-operator-audience-split.md)のRPC側フラグと表示側フィルタの対応が将来ズレるリスクがある(生成物自体に`operator_only`相当のメタデータを含めることで軽減する)

### Risks
- `/docs/*`が未認証で誰でも到達可能になるため、生成物にRPC/CLI/MCPツールの入力スキーマ以上の情報(例: 内部実装の詳細、将来的に機密扱いになりうる情報)が含まれないよう、生成パイプライン側で意図的にレビューする必要がある

## Related

生成パイプラインの詳細は[ADR-0037](0037-reference-docs-generated-per-surface-not-via-unified-generator.md)、全体設計は[docs-portal-design.md](../design/docs-portal-design.md)、Web Console全体の設計は[web-console-design.md](../design/web-console-design.md)、Tenant/Operatorの権限分離は[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)。
