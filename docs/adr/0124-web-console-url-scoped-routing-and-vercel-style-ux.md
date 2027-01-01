# ADR-0124: Tenant ConsoleのスコープをURLパスに入れ、一覧→詳細→タブの階層でページ遷移させる

**Date**: 2026-10-23
**Status**: accepted
**Deciders**: lon9, Claude
**Plan**: [web-console-ux-renewal-plan.md](../design/web-console-ux-renewal-plan.md)

## Context

Tenant Console（`web/console`）の選択中Organization/Project/Environmentは`localStorage`にだけ保持されており（`lib/current-project.ts`等）、URLに現れない。このためリンクを共有しても、受け取った人には送り主の選択が反映されない。

また、Application/Function/Databaseの詳細は1ページにパネルを並べる構成で、URLで指せるのはStorageの`buckets/:name`だけである。タブ・フィルタ・検索語もstateに閉じていて、リロードで失われる。

ナビゲーションは約30項目のフラットなリスト、ダッシュボードはユーザー情報の表示のみ、デザインシステムは7コンポーネントと色トークンのみで、ラベルの大半は英語のベタ書きである。UI/UXを刷新するにあたり、URL設計とページ粒度を先に固定する必要がある。

## Decision

1. **スコープはパスに入れる**（Vercel型）。`/o/:org`（Organization）、`/o/:org/p/:project`（Project）配下にProjectスコープのリソースを置く。`/`は`localStorage`に覚えた最後のOrg/Projectへリダイレクトするだけに使う。`localStorage`はそれ以外でスコープの真実としない。
2. **URLが唯一の真実**とする。`CurrentOrganization/Project/EnvironmentProvider`はURLパラメータから導出する形に置き換える。
3. **Environmentスコープのリソースは`/e/:env`配下に置く**（`/o/:org/p/:project/e/:env/applications/:app`）。EnvironmentはApplication/Function/Database/Build/Release/Config/Git Credential/Custom Domainの名前空間であり、リソースURLがEnvironmentなしでは一意にならないため、クエリではなくパスで表す。`environment_id`を持たないリソース（Storage/Pub/Sub/Registry）と、Environment横断の画面（Dashboard、Environments一覧、IAM、Audit、Usage、Notifications）は`/e/:env`の外に置く。Environmentの切替はトップバーのスイッチャーで行い、現在のリソース種別の一覧へ遷移する。
4. **ページ粒度は一覧→詳細の2階層**とし、詳細は**子ルートのタブ**（例: `applications/:app/{releases,logs,metrics,settings}`）にする。長い作成フォームは`/new`ページ、短いものはダイアログにする。削除など破壊的操作は`settings`に集約する。
5. **タブは子ルート、フィルタ・検索語・期間・ページ番号はクエリ**にし、リロードと共有で同じ画面が復元できるようにする。Storageのオブジェクトパスも`*`でURLに含める。
6. **URLには人が読める名前を使う**。一意なslugがバックエンドに無い間は`<name>-<完全なID>`形式とし、末尾のIDで`Get`する（`Get*` RPCはID指定のみで、name・短縮IDで引くRPCも`List*`のフィルタも無いため）。名前部分は表示用で、解決には使わない。slugのバックエンド導入は別ADR・別タスクとする。
7. **権限なし・存在しないURLは専用の403/404画面**で理由を示し、そこからOrg/Projectを切り替えられるようにする。
8. **旧URL（`/applications`等）のリダイレクトは作らない**（pre-releaseの互換性ポリシー）。
9. デザインはVercelを参考にする。UIライブラリは従来どおりshadcn/ui方式（Radix + Tailwind）で`packages/ui`を拡充し、テーマは`light/dark/system`の手動切替にする。
10. **i18nはenを正**とし、jaを追加する。ラベルは画面移行と同時にキーへ移す。

## Consequences

- リンク共有・リロード・ブラウザバックが期待どおり動く。E2Eで「別ユーザーが共有リンクを開ける」ことを検証できる。
- 全ルート・全リンク・全featureのスコープ参照が変わる大きな変更になる。段階移行はせず、移行PRごとに旧実装を削除する。
- `<name>-<完全なID>`は名前変更でURLが変わる。IDで解決するので旧URLも有効だが、正規URLへの置換（`replace`）が要る。URLは長くなる。
- ナビの再編・パンくず・コマンドパレットはURL階層に依存するため、ルーティング基盤（Phase 2）が先行する。
- Operator Consoleは対象外。`packages/ui`を共有するため、基盤の変更で壊れないことだけ確認する。

## Alternatives considered

- **`<name>-<短縮ID>`にする**: 解決に`List`の全ページ取得と前方一致が要り、1URLで複数RPCが走るため却下（Phase 0のRPC調査）。
- **Environmentをクエリ`?env=`で表す**: 当初案。リソース詳細URLがクエリ欠落時に曖昧になり、共有リンクで別Environmentを開く事故が残るため、パスに変更した。
- **スコープをlocalStorage+クエリで持つ**: 共有リンクにクエリを毎回付ける必要があり、付け忘れで別Projectを開く事故が起きるため却下。
- **BFF/GraphQLでダッシュボード用の集約APIを作る**: web-console-design.md 11章のYAGNI方針を維持し、まず既存RPCの並列呼び出しで実装する。
