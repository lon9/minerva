# ADR-0179: WebUIからの作成は`manifest`サービスで行い、登録したテンプレートと貼り付けたマニフェストを同じ経路で適用する

**Date**: 2026-12-21
**Status**: accepted
**Deciders**: lon9, Claude

## Context

定義した構成（Web＋DBなど）を、Web Consoleから1回の操作で作れるようにしたい。主な使い方は、登録したテンプレートを一覧から選ぶ方式である。その場のマニフェスト（貼り付け、AIの設計結果）も適用できるようにする。

宣言的applyの差分と適用は`sdk/go/manifest`にある（[ADR-0130](0130-declarative-apply-with-names-field-mask-updates-and-etag.md)）。同ADRの決定13は、WebUIからの適用を、状態を持たない`manifest`サービスとして別のADRで決めるとした。テンプレートの仕組みは無い。

## Decision

1. **`manifest`サービスを足す**。`PlanManifest`（読み取りのみ）と`ApplyManifest`を持つ。リソースの読み書きは利用者のトークンをそのまま転送して行い、各サービスが本人として認可し、監査に残す。CLIと`ai`はこのサービスに依存しない（ADR-0130決定13）。
   - **独立したバイナリ**（`cmd/manifest-admin`）にする。転送される利用者のトークンと、Phase 3の信頼済みシステムサービスの身元を、このプロセスに閉じるためである。
   - **常時有効（`ALWAYS_ON`、[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)の2026-12-23追記）**にする。有効化で用意するものが無く、適用は本人の権限で認可するためである。使える人は、権限`manifest.apply`（決定5）で絞る。当初は有効化制にしていたが、2026-12-23に改めた。
2. **適用の入力は2種類で、経路は1つ**。テンプレート（IDと版とパラメータ値）か、マニフェストの本文を受ける。テンプレートはサーバーでマニフェストに展開してから、同じ`plan`／`apply`に渡す。
3. **テンプレートは、パラメータの宣言とマニフェストの組**とする。
   - パラメータは名前、型（文字列、整数、真偽）、説明、既定値を持つ。
   - 置換は、YAMLを解析した後の文字列の値の中だけで行う（`${名前}`）。キーは置換しない。`${app}-db`のような部分置換はできる。整数と真偽の型は、値全体が`${名前}`の場合にだけ使える。入力値でリソースや項目は増やせない。
   - 展開後の結果は、同じ`manifest.Parse`で検証し直す（名前の形式、重複の検出が効く）。
   - テンプレートは`metadata.project`を書けない。Project（と指定があればEnvironment）は、サーバーがリクエストの値を`Scope`として強制する。
   - 版は不変で、直すときは版を足す。
   - シークレットの値は持てない（ADR-0130決定9）。
4. **テンプレートだけを保存する**。`manifest`サービスのPostgresに置く。適用した結果や望ましい状態は保存せず、状態ファイルも持たない（ADR-0130決定1は変えない）。テンプレートを消しても、作ったリソースは残る。
5. **テンプレートの範囲は、共通、組織内、Project内の3つとする**。
   - **共通テンプレート**: 運用者（Platform Operator）が登録し、`manifest`を有効にした全Projectで使える。作成・版の追加・削除は運用者向けのサービス（[ADR-0022](0022-iam-platform-admin-network-boundary.md)、[ADR-0023](0023-operator-only-rpcs-on-platform-admin-service.md)の作法。内部のentryPoint、`RequireOperator`）に置き、Operator ConsoleとOperator CLIから操作する。
   - **Project内のテンプレート**: 利用者が登録し、そのProjectで使う。テンプレートの持ち主は常にProjectである（共通を除く）。
   - **組織内への公開**: Projectのテンプレートの版を、同じOrganizationの、`manifest`を有効にした全Projectに公開できる。テンプレート置き場のProjectを作るかは利用者の運用に任せ、専用の種類のProjectは作らない。
     - 公開できるのは、そのOrganizationのownerで、置き場のProjectで`manifest.template.get`を持つ人だけとする。ownerの確認は`CheckMembership`で行う。Organizationのメンバーは自分でProjectを作れるので、Projectの権限だけで公開できると、誰でも組織全体の一覧にテンプレートを載せられるためである。
     - 公開は版を固定する。版を足しても、公開されている版は変わらない。新しい版は、ownerがもう一度公開する。版を固定しないと、置き場のProjectの利用者が、ownerの確認なしに中身を差し替えられる。
     - 公開の取り消しは、Organizationのownerと、置き場のProjectで削除の権限を持つ人ができる。
     - 公開の記録には、その時点の`organization_id`を持つ。
     - 公開された版は、同じOrganizationのProjectから読めるようになる。パラメータの既定値を含むマニフェスト全体が見えるので、公開の画面でそれを示す。
   - 一覧と取得は`project_id`を取り、そのProjectの`manifest.template.get`で認可して、Project内のもの、そのProjectのOrganizationに公開されたもの、共通のものを返す。使う側のOrganizationの照合はProjectの`organization_id`で行う。
   - **権限**。`manifest.apply`（`PlanManifest`と`ApplyManifest`を呼ぶ）と、`manifest.template.*`（参照、作成、削除）を足す。`manifest.apply`は入口の権限である。リソースの読み書きは、本文でもテンプレートでも、利用者本人の権限で各サービスが認可する。`manifest.apply`で、できることは増えない。
6. **適用は、確認した`plan`と同じ内容のときだけ行う**。画面は、入力、差分の表示、適用の順にする。`PlanManifest`は、展開後のマニフェストと差分の項目から作るハッシュを返す。`ApplyManifest`はそのハッシュを必須とし、自分で作り直した`plan`のハッシュと違えば、何も書かずに`ABORTED`で止める。サーバーは`plan`を保存しない。確認後、書き込みの途中で起きた変更は、ADR-0130決定8の競合の扱いに従う。
7. **`ApplyManifest`はサーバーストリーミング**で、1件終わるごとに結果を返す。依存の待ち（辺ごとに最大60秒、ADR-0130決定14）と、`release`のBuild待ち（既定2分）があるためである。開始直後に最初の通知を送り、待っている間も進捗を送って、無通信で切られないようにする。`sdk/go/manifest`の`Apply`は結果を最後にまとめて返すので、1件ごとの通知を足す。
   - 画面を閉じて切れた場合は、そこで止まる。途中まで適用すると差分が変わるので、同じハッシュでは再適用できない。**もう一度`PlanManifest`を呼び、残りを確認してから適用する**と収束する。
   - **利用者のトークン（寿命10分）**: Consoleは適用の直前にトークンを更新する。`manifest`は、残りが約3分未満（依存の待ちとBuild待ちの合計）なら次のリソースを始めずに止め、再度の`plan`を促す。残りは、ForwardAuthが検証済みのトークンの`exp`で見る。refresh tokenはサーバーに渡さない。
8. **初版の制限**: 置換（削除して作り直す変更）と`prune`は行わない。置換が必要な項目は表示して止める。
9. **管理元の印は、CLIの既定と分ける**。CLIの既定（`project-<projectId>`）を使うと、後でCLIから`apply --prune`をしたとき、画面から作ったリソースが削除の候補になる。画面からの適用は、テンプレートなら`template-<テンプレートID>`、本文なら`console`とする。`adopt`はしない。
10. **サービスの有効化は、利用者の操作にする**。`plan`は未有効のサービスを返し、Consoleが有効化を提案する。`apply`は自動で有効化しない。
11. **シークレットは適用の前に入力する**。版の無いSecretを参照するConfigは作れない（ADR-0130決定9）。Secretの作成（`CreateSecret`）と値の追加（`AddSecretVersion`）は別のRPCである。Consoleは、`plan`で版の無いSecretを示し、入力欄を出す。適用の操作で、まだ無いSecretを作り、値を追加し、その後で`ApplyManifest`を呼ぶ。値は`manifest`サービスを通らない。この書き込みで`plan`のハッシュが変わらないように、ハッシュにはSecretの有無と版の有無を含めない。
12. **テンプレートの作り方**: Consoleで本文（貼り付け、AIの設計結果）を「テンプレートとして保存」する。既存の構成からは、`minerva export`の出力を元にする。

13. **実装時の決定**（2026-12-22）。
    - `manifest.apply`は、Writer以上の基本ロールに含める。専用の事前定義ロールは作らない。
    - `PlanManifest`と`ApplyManifest`は、どちらもMCPツールにする。`ApplyManifest`は実行前の確認が要る。MCPのトークンは他のツールと同じく各サービスへ転送されるので、できることは本人の権限と`mcp:write`の範囲を超えない。画面の差分確認は通らない。
    - SDK（Go、TypeScript、Python）には`ManifestService`のクライアントを置かない。CLIとSDKの利用者は、直接適用できる。CLIのテンプレート操作は、生成されたクライアントを直接使う。
    - テンプレートの参照（`manifest.template.get`）はReader以上、作成と削除はWriter以上。テンプレートのRPCもすべてMCPツールにする。
    - 文字としての`${`は`$${`と書く。テンプレートではYAMLのアンカーと別名を使えない（置換の回数と展開後の大きさを抑えるため）。

14. **組織内公開と共通テンプレートの実装時の決定**（2026-12-22）。
    - 公開する版は番号で指定する。「最新」は指定できない。確認した版と違う版が公開されないようにするためである。
    - 公開の記録はテンプレートごとに1件で、公開し直すと置き換わる。
    - 別のProjectから見た公開テンプレートと、利用者から見た共通テンプレートは、作成者を返さない。
    - Projectの`organization_id`は5分キャッシュする。Organizationの役割はキャッシュしない。
    - Organizationのownerは、持ち主のProjectの権限が無くても取り消せる。
    - 共通テンプレートの操作はPlatform Operatorだけに許す。信頼済みシステムサービス（platform automationを含む）は呼べない。

## Alternatives Considered

### Alternative 1: ブラウザで差分を計算し、各サービスのAPIを直接呼ぶ
- **Pros**: 新しいサービスが要らない
- **Cons**: `sdk/go/manifest`の依存順、競合の再試行、比較をTypeScriptで二重に持つ
- **Why not**: CLIと挙動がずれる

### Alternative 2: 組み込みのテンプレートをリポジトリで配るだけにする
- **Pros**: 保存先も権限も要らない
- **Cons**: 利用者が自分の構成を登録できない
- **Why not**: 利用者が定義した構成を登録して使うことが目的である

### Alternative 3: テンプレートをGitリポジトリから読む
- **Pros**: 版と差分がGitで管理できる
- **Cons**: Git連携が無いと使えず、画面だけで登録できない
- **Why not**: 画面で完結しない。後から取り込み元として足せる

### Alternative 4: 適用を非同期の実行（run）にする
- **Pros**: 画面を閉じても続く
- **Cons**: 実行の状態とトークンを保持する必要がある
- **Why not**: 状態を持たない方針に反する。再適用で収束できる

### Alternative 5: テンプレートの持ち主をOrganizationにする
- **Pros**: 置き場のProjectが要らない
- **Cons**: 作成、版、削除の権限を、`pkg/authz`を使わないOrganizationのメンバー表（[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)）の上に作り直す。編集者を細かく指定できない
- **Why not**: 持ち主をProjectにして公開する形なら、編集の認可はそのまま使え、増えるのは公開の確認だけである

### Alternative 6: 既存のバイナリに同居させる
- **Pros**: プロセスが増えない（無負荷のGoサービスは実測で約30〜77MB）
- **Cons**: `ai-admin`は任意の機能で、LLMの資格情報を持つ。`project-admin`は基盤の中核である。どちらも、利用者のトークンの転送と組織の確認の権限が、同じプロセスに加わる
- **Why not**: 1プロセス分の節約より、権限を分けることを優先する

## Consequences

### Positive
- 画面とCLIが同じエンジンを使う
- 適用は本人の権限を超えない

### Negative
- 利用者は、使う前にProjectで`manifest`を有効にする必要がある
- サービスが1つ増える（proto、3言語のSDK、`cmd/`、Helm、Traefik、dev、MCPの注釈、docs）
- `manifest`サービスは`CheckMembership`とProjectの組織の参照のために、信頼済みシステムサービスとしての登録と、呼び出し許可（`pkg/caller`）が要る
- Projectを削除したら、そのテンプレートと公開の記録も消す後始末が要る
- `manifest`サービスが、テンプレートのためのDBと権限を持つ。ADR-0130のTODOのPhase 10にあった「独自の権限なし」は、リソースの認可を各サービスに委ねるという意味になる

### Risks
- テンプレートの作者（共通テンプレートは全Project、組織内公開はOrganization全体に影響する）が、適用する人の権限でリソースを作らせられる（任意のイメージ、外部公開など）。対策は、登録の権限を絞ることと、適用前の確認である。差分のリソース名と操作だけでは中身を判断できないので、展開後のマニフェストも見せる

## 未決事項

- 動いているProjectの構成を丸ごとテンプレートにする操作。`minerva export`はApplicationの`release`を出力しないので、初版では入れない
- `template-<テンプレートID>`の印は、同じスコープで同じテンプレートを2回使うと共有される。`prune`を有効にする前に、適用ごとの識別子を決める
