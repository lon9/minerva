# ADR-0075: サービスは依存関係とライフサイクルの性質を`ServiceOperatorService`で自己申告し、Project Serviceが有効化・削除の順序を導く

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md) Decision 2・3（申告内容とレジストリの列の拡張）、[ADR-0030](0030-project-service-enablement.md)（有効化・無効化に依存関係の検査を追加）、[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md) Decision 3（暫定の`deletion_order`を、この申告から導く順序に置き換える）

## Context

ADR-0029は、各サービスが`DescribeCatalog`で権限・ロールを自己申告し、IAMがpullして`trusted_system_services`（サービス名→`operator_endpoint`のレジストリ）に登録する形を確立した。ADR-0030は、`OnProjectServiceEnabled`による有効化通知を加えた。

ADR-0074は、Project Serviceが依存の逆順でProject削除をカスケードする前提を置いた。しかし現状の申告契約には、次の情報がない。

- サービス間の依存関係（BuildはRegistryを使う、など）
- 常時有効か、Projectごとの任意加入か
- `OnProjectDeleted`を実装しているか

これらをProject Serviceにハードコードすると、サービスが増えるたびにProject Serviceを改修することになり、ADR-0029が排除した構造（コアが周辺を知る）に戻る。専用のカタログサービスを新設する案は、規模（サービス10前後）に対して過剰であり、ADR-0074 Alternative 4で見送っている。

## Decision

### 1. `DescribeCatalog`の応答に、ライフサイクル宣言を追加する

`DescribeCatalogResponse`に`ServiceLifecycleSpec lifecycle = 3`を追加する。

| フィールド | 意味 |
|---|---|
| `enablement` | `ALWAYS_ON`（全Projectで常時有効、`EnableService`の対象外）または`OPT_IN`（Projectごとに`EnableService`で有効化） |
| `depends_on` | このサービスが動作に必須とするサービス名の一覧（ハード依存のみ） |
| `handles_project_deletion` | `OnProjectDeleted`を実装しているか |

- **ハード依存のみ**を申告する。「あれば便利」「設定すれば使える」程度のソフト依存（例: 監査ログのアーカイブが、設定時にのみStorageを必要とする）は含めない。ソフト依存は、そのサービス自身が設定時に検査する
- 既存の`DescribeCatalog`の呼び出し元（IAMの`InitializeServiceCatalog`）は変えない。フィールド追加のみで後方互換

### 2. IAMのレジストリにライフサイクル宣言を保存する

`InitializeServiceCatalog`が、権限・ロールの登録に加えて、`lifecycle`を`trusted_system_services`の追加列（`enablement`、`depends_on`、`handles_project_deletion`）へ保存する。新規テーブルは作らない（ADR-0029 Decision 3の踏襲）。

- 保存時に、依存グラフの**循環を検査して拒否**する
- 未登録のサービスへの依存は、登録時には許容する（登録の順序に依存させないため）。ただし、有効化時に検査する（Decision 4）
- Project Serviceは、既存の`GetTrustedSystemServiceByName`に加えて、ライフサイクル宣言つきの一覧を引く読み取りRPC（`ListRegisteredServices`）を使う

### 3. `ServiceOperatorService`に`OnProjectDeleted`を追加する

```proto
rpc OnProjectDeleted(OnProjectDeletedRequest) returns (OnProjectDeletedResponse);

message OnProjectDeletedRequest { string project_id = 1; }
message OnProjectDeletedResponse {
  enum Status { STATUS_UNSPECIFIED = 0; DONE = 1; IN_PROGRESS = 2; FAILED = 3; }
  Status status = 1;
  string reason = 2;  // FAILEDのとき
}
```

契約はADR-0074 Decision 2の通り、**冪等**で、同じ呼び出しの再実行がポーリングを兼ねる。`handles_project_deletion`が`false`のサービスには、呼び出さない。ガードは既存と同じく`pkg/caller`（信頼済みシステムサービスまたはOperator）とする。

### 4. 有効化・無効化・削除の順序を、依存グラフから導く

Project Serviceは、次の規則を適用する。

- **有効化**: `EnableService(x)`は、`x`の`depends_on`の推移閉包のうち`OPT_IN`で未有効のものを、先に依存先から順に自動で有効化する。`ALWAYS_ON`の依存先は、すでに有効とみなす。依存先が未登録のときは失敗する
- **無効化**: `DisableService(x)`は、`x`に依存する有効済みサービスが1つでもあれば拒否する（強制オプションは設けない）
- **Project削除のカスケード**: 依存元を先、依存先を後にして段階実行する（依存グラフの逆トポロジカル順）。同じ段のサービスは並列でよい。IAMは、他の全サービスに依存するものとして最後の段に置く（ADR-0074 Decision 4）。ADR-0074の暫定`deletion_order`は廃止する

### 5. 【追記 2026-09-29】依存の辺に種類（`HARD`/`SOFT`）を持たせ、グラフを1つにする

Decision 1の「ハード依存のみ」と、`depends_on`が名前の一覧であるという定義を、次の通り置き換える。削除順序だけの制約を別の仕組みで持つ案（`deletion_after`）は取り下げ、依存グラフに一本化する。

`lifecycle.depends_on`を`repeated ServiceDependency`にする。

```proto
message ServiceDependency {
  enum Kind { KIND_UNSPECIFIED = 0; HARD = 1; SOFT = 2; CLEANUP = 3; }
  string service_name = 1;
  Kind kind = 2;
}
```

| 種類 | 意味 | 有効化 | 無効化 | 削除順序 |
|---|---|---|---|---|
| `HARD` | それなしでは主機能が動かない | 依存先を自動で有効化 | 依存元が有効なら拒否 | 依存元が先 |
| `SOFT` | 特定の設定のときだけ必要 | 何もしない | 拒否しない | 依存元が先 |
| `CLEANUP`（2026-10-30追記） | 依存先が所有するリソースの中で動く | 何もしない | 拒否しない | 依存元が先。依存元が有効なら、依存先が未有効でも、依存先の`OnProjectDeleted`を宛先に含める |

- 辺が削除順序に効くのは、**両端のサービスがカスケードのスナップショットに含まれるときだけ**（一度でも有効にしたサービスと`ALWAYS_ON`。ADR-0076の2026-12-23追記）。片方が含まれなければ、その辺は無視する。ただし`CLEANUP`の辺は、依存元が含まれれば依存先をスナップショットに加える（[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)の「クリーンアップ依存」）
- **全サービスがIAMに`HARD`依存する**（認可のため）。IAMは`ALWAYS_ON`なので、自動有効化・無効化拒否は起きない。これによりIAMは、依存グラフ上の末端として自然に最後の段になる。ADR-0074 Decision 4の「IAMを最後の段に特別扱いで置く」は廃止する（ADR-0074の同日の追記を参照）
- IAM自身も、Decision 3の`OnProjectDeleted`を実装する。Project Serviceが専用のRPCを直接呼ぶ経路は設けない
- `SOFT`の辺の具体例: 監査ログのアーカイブ → Storage、`source.type=tarball`のBuild → Storage。ADR-0076の「ソフト依存」は、この`SOFT`の辺として宣言する
- 循環の検査（Decision 2）は、`HARD`・`SOFT`・`CLEANUP`の全ての辺に対して行う

## Alternatives Considered

### Alternative 1: Project Serviceに、サービス名と依存関係をハードコードする
- **Pros**: 最も単純。申告契約の拡張が不要
- **Cons**: サービスが増えるたびにProject Serviceを改修する。ADR-0029が排除した構造（コアが周辺を知る）に戻る
- **Why not**: サービスの追加手順が「申告を実装するだけ」であるという、ADR-0029の利点を失う

### Alternative 2: 依存関係を、Projectごとの設定として運用者が管理する
- **Pros**: 柔軟。サービス側の実装が不要
- **Cons**: 依存の事実はコードが決めるもので、設定とコードがずれる。設定漏れがそのまま順序の誤りになる
- **Why not**: 依存を最もよく知るのはサービス自身であり、自己申告が正確

### Alternative 3: 専用のカタログサービスを新設し、依存管理・プロビジョニングを担わせる
- **Pros**: 責務が明確に分離される
- **Cons**: サービスが1つ増える。現状の規模では、既存のIAMレジストリとProject Serviceの状態テーブルで足りる（ADR-0074 Alternative 4）
- **Why not**: 規模に対して過剰。申告契約と状態の境界を先に固めておけば、後から切り出せる

### Alternative 4: 依存関係を、実行時のRPC呼び出しから自動的に推論する
- **Pros**: 申告漏れが起きない
- **Cons**: 実行時の依存はトレースが必要で、削除・有効化の順序という静的な制約には使えない。ソフト依存とハード依存の区別もつかない
- **Why not**: 順序制約には、宣言的な静的情報が要る

## Consequences

### Positive
- 新しいサービスを足すとき、Project Serviceの改修が不要になる（申告するだけで、有効化・削除の順序に組み込まれる）
- 依存関係が1か所（レジストリ）に集まり、循環と未登録依存を機械的に検出できる
- 無効化時の「依存されているサービスは消せない」検査が、Google Cloudの挙動と揃う

### Negative
- 各サービスが、ライフサイクル宣言と`OnProjectDeleted`を実装する必要がある
- 申告した`depends_on`が実態とずれると、順序が誤る。宣言を、サービスの結合テストで検証する仕組みが要る
- `trusted_system_services`のスキーマと、`ServiceOperatorService`のprotoが変わる（buf lint/breakingの確認が要る）

### Risks
- ハード依存とソフト依存の線引きが曖昧だと、不要な自動有効化や、無効化の拒否が起きる。判断基準は「そのサービスが、依存先なしでは自分の主機能を提供できないか」とする
- 依存グラフが深くなると、有効化・削除の所要時間が延びる。段数の上限は設けず、実測で問題になった時点で見直す
- 申告の更新（`InitializeServiceCatalog`の再実行）が、有効化済みProjectの依存関係と矛盾する変更（依存の追加）を含む場合の扱いは未決定。依存の追加は、既存Projectの有効状態を変えない（新規の有効化時にのみ検査する）方針とし、実装時に確認する

## 追記（2026-10-17）: 説明文の申告とテナント向け一覧

`ServiceLifecycleSpec`に`description`（サービスの一行説明）を加え、`trusted_system_services.description`へ保存する。説明文を書く場所は各サービスの申告の1か所だけで、Operator向けの`ListRegisteredServices`（`RegisteredService.lifecycle.description`）も、下記のテナント向けRPCも、同じレジストリを元にする。

テナントのWeb ConsoleはIAMのレジストリ（platform RPC）を読めないため、Servicesページは固定の一覧を持っていた。代わりに`ProjectService.ListAvailableServices(project_id)`を追加した。Project Serviceが既存の`ServiceRegistry`（`ListRegisteredServices`）から`OPT_IN`のサービスだけを残し、`service_name`・`description`・依存先（`required_services`＝`HARD`、`optional_services`＝`SOFT`）に絞って返す。依存先は`OPT_IN`のものだけを載せる（`ALWAYS_ON`のiam等は有効化の対象でないため）。`operator_endpoint`・`grantable_roles`・`handles_project_deletion`はテナントに見せない。認可は`ListEnabledServices`と同じ`project.service.read`で、新しい権限は増やさない。新しいサービスを`OPT_IN`で登録すれば、Consoleを変更せずに一覧へ出る。

## Related

- [ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md): pull型のカタログ申告と、`trusted_system_services`のレジストリ化（本ADRの拡張元）
- [ADR-0030](0030-project-service-enablement.md): `OnProjectServiceEnabled`と有効化の仕組み
- [ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md): 本ADRの申告が順序の入力になる、Project削除の非同期カスケード
- [ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md): どのサービスを常時有効・任意加入とするかの分類
