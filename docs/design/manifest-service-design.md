# manifest サービス設計

WebUIとMCPから[宣言的マニフェスト](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)を適用するサービス（`manifest-admin`）。決定は[ADR-0179](../adr/0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)。テンプレートは共通、組織内、Project内の3つの範囲（同ADR決定3〜5）を扱う。

## 構成

| 部品 | 役割 |
|---|---|
| `proto/paas/manifest/v1` | `ManifestService`（`PlanManifest`、`ApplyManifest`、テンプレートの作成、版の追加、一覧、取得、削除、公開、取り消し）と`ManifestPlatformAdminService`（共通テンプレート） |
| `services/manifest` | 認可、入力の検査、`plan`のハッシュの照合、進捗の送信 |
| `cmd/manifest-admin` | 待ち受け `:8134`（`ManifestService`、Traefik経由）と `:8135`（`ServiceOperatorService`と`ManifestPlatformAdminService`、内部のみ） |
| `services/manifest/template` | テンプレートの検査と展開 |
| `db/manifest`、`db/manifestrepo` | テンプレート、版、公開の記録のPostgres |
| `sdk/go/manifest` | 解析、差分、適用のエンジン（CLIと共有） |

保存するのはテンプレートだけで、適用の結果や望ましい状態は持たない。リソースの読み書きは、呼び出し元のアクセストークンをそのまま公開ゲートウェイ（`MANIFEST_ADMIN_GATEWAY_URL`）へ転送し、各サービスが本人として認可して監査に残す。

## 認可

- 入口の権限は`manifest.manifests.apply`（Writer以上の基本ロール）。サービスは常時有効で、Projectでの有効化は要らない。権限の無い利用者は`PERMISSION_DENIED`になる。
- 本文の`metadata.project`は、リクエストのProject（idか名前）だけを書ける。
- リクエストで`environment`を指定すると、Environmentに属するすべてのリソースがそこへ移る。移した結果、同じリソースが2つになる本文は`INVALID_ARGUMENT`にする。
- テンプレートは`manifest.templates.read`（Reader以上）で一覧と取得、`manifest.templates.create`（Writer以上、版の追加も）と`manifest.templates.delete`（Writer以上）で変更する。テンプレートで`plan`／`apply`するには、`manifest.manifests.apply`と`manifest.templates.read`の両方が要る。拒否は監査に残す。
- MCPのトークンは、MCPツールであるRPCしか呼べない。適用が呼ぶRPCがすべてツールであることは、`services/mcp-adapter`のテストで確認する。

## plan と apply

- `plan`のハッシュ（`manifest.PlanHash`）は、展開後の各リソースと、変更する項目の現在の値から作る。Releaseが使うConfigのリビジョンを含む。Secretの作成と版の有無では変わらない。
- 既にあるApplicationの`release`、またはJobの`buildId`、`container`、`configRef`が変わる`plan`は、紐づいたServiceAccountと持つRoleを警告に出し、ハッシュに含める（ADR-0180）。IAMを宣言しないマニフェストでも出す。読み取り権限が無ければ「確認できない」という警告にする。
- 既にあるServiceAccountを使う場合は、直接のRoleに加えて、IAMが計算する実効権限（`ListServiceAccountPermissions`。グループ経由を含み、有効化していないサービスの分も含む）のうち、表示したRoleに無いキーも警告に出し、ハッシュに含める。他のProjectで持つ権限は出さない。
- 既にあるワークロードが別のServiceAccountに紐づけ済みの場合、紐づけを宣言する`plan`は失敗する。
- `ApplyManifest`は、自分で作り直した`plan`のハッシュが一致しなければ、何も書かずに`ABORTED`で止める。置換と`prune`は行わない。作ったリソースの管理元の印は`console`。
- 応答は、開始直後の1件、1リソースごとの結果、10秒ごとの生存通知、最後の`finished`の順。書き込みを始める前の失敗はRPCのエラー、始めた後は`finished.converged=false`で返す。
- トークンの残りが3分未満のときは、次のリソースを始めない。もう一度`plan`して残りを適用する。
- 画面やクライアントが切断すると、そこで止まる。

## テンプレート

- テンプレートは名前（Project内で一意）と説明を持ち、版は不変。版はマニフェストの本文とパラメーターの宣言の組。
- パラメーターは名前、型（文字列、整数、真偽）、説明、任意の既定値。
- `${名前}`はYAMLを解析した後の文字列の値の中だけで置換する。キーは置換しない。文字としての`${`は`$${`と書く。整数と真偽は、値全体が`${名前}`のときだけ使える。
- アンカー、別名（alias）、マージキー（`<<`）は使えない。入れ子は50段まで。`metadata.project`は書けない。展開後の本文は、本文の大きさの上限と`manifest.Parse`で検査し直す。
- 登録と版の追加では、プレースホルダーと仮の値で展開した本文の構造（`kind`、項目名、`metadata.name`の有無）を`manifest.CheckStructure`で検査する。すべてのパラメーターに既定値がある場合は、既定値で展開した本文を`manifest.Parse`で検査する。値が決まらないと分からない誤り（名前の形式、列挙値、参照先の有無など）は、`plan`で分かる。
- 登録と版の追加は、宣言していないパラメーターや展開できない本文を拒否する。`plan`／`apply`と同じ同時実行数の上限を受ける。
- 整数の値は10進数に書き直す（`010`は10）。
- `plan`の応答は展開後の本文（`expanded_manifest`）を返し、Consoleはそれを差分と一緒に表示する。
- テンプレートで作ったリソースの管理元の印は`template-<テンプレートID>`。
- Projectを削除すると、`ServiceOperatorService.OnProjectDeleted`でそのProjectのテンプレートを消す。以後の作成は拒否する。
- `manifest`は常時有効（ADR-0076）なので、Project削除の後始末は必ず呼ばれる。
- 作成、版の追加、削除、公開、取り消しは監査に残す。本文とパラメーターの値は記録しない。

## テンプレートの範囲

一覧、取得、`plan`、`apply`は、`project_id`のProjectから次の3つを読む。認可は、どの範囲でもそのProjectの`manifest.templates.read`である。

| 範囲 | 読めるもの | 変更できる人 |
|---|---|---|
| Project内 | 自Projectのテンプレートの全版 | そのProjectの`manifest.templates.create`／`delete` |
| 組織内 | 同じOrganizationの別のProjectが公開した版だけ | 持ち主のProject（取り消しはOrganizationのownerも） |
| 共通 | 全版 | Platform Operator（`ManifestPlatformAdminService`） |

- 読み取りの条件はリポジトリの1か所にある。テナント側の`TemplateStore`は共通テンプレートを変更するメソッドを持たず、変更は持ち主の`project_id`を条件にする。
- **公開**（`PublishTemplate`）は、持ち主のProjectの`manifest.templates.read`と、Organizationのownerの両方が要る。版は番号で指定し、「最新」は指定できない。版を足しても公開の版は変わらず、公開し直すと置き換わる。削除を依頼した（または後始末中の）Projectからは公開できない（`FAILED_PRECONDITION`。状態は`GetProjectState`で確かめ、確かめられなければ拒否する）。公開済みのものはそのまま残り、取り消しはできる。
- **取り消し**（`UnpublishTemplate`）は、記録した`organization_id`のowner（持ち主のProjectの権限は不要）か、持ち主のProjectの`manifest.templates.delete`を持つ人ができる。
- 別のProjectから見た公開テンプレートは、最新の版が公開の版になり、作成者は返さない。取り消すと、そのテンプレートでの`apply`は`NOT_FOUND`になる。
- Organizationの確認（Projectの所属と役割）は、`manifest`自身のサービスアカウントで`ProjectPlatformAdminService.GetProjectOrganizations`と`OrganizationPlatformAdminService.CheckMembership`を呼ぶ。所属は5分キャッシュし、役割は毎回確認する。確認に失敗したら`UNAVAILABLE`で拒否する。自Projectのテンプレートと共通テンプレートの取得と`plan`は、所属の確認なしで動く。
- `MANIFEST_ADMIN_ORGANIZATION_PLATFORM_ADMIN_ADDR`と`MANIFEST_ADMIN_PROJECT_PLATFORM_ADMIN_ADDR`が未設定の構成では、公開は`FAILED_PRECONDITION`で、公開テンプレートは見えない。
- 持ち主のProjectを削除すると、後始末で公開の記録も消える（`manifest`は常時有効なので、後始末は必ず呼ばれる）。
- 共通テンプレートの変更は、内部用Projectの監査に`actor_type=operator`で残す。
- テンプレートは、作者が指定したイメージと、適用先のProjectにある既存のSecret、Database、KVへの参照（Configの`secretRefs`など）を組み合わせられる。適用した人の権限が足りれば、そのイメージに値が渡る。対策は、公開できる人をownerに限ること、版の固定、`plan`が表示する展開後の本文の確認である。

## 上限

| 項目 | 既定値 |
|---|---|
| 本文の大きさ | 256 KiB |
| リソースの数 | 100 |
| 別名（YAMLのalias）を展開した後の大きさ | 8 MiB（本文全体で） |
| 同時に実行する`plan`／`apply` | 全体で8、利用者ごとに2（超えたら`RESOURCE_EXHAUSTED`） |
| `plan`と、適用を始める前の確認の時間（適用内の再`plan`は適用の時間に含む） | 1分 |
| 1回の適用の時間 | 10分 |
| 依存やBuildの確認の間隔 | 2秒（利用者のゲートウェイのレート制限に数えられる） |
| Projectのテンプレート数 | 100 |
| テンプレートの版の数 | 100 |
| テンプレートのパラメーター数 | 50 |
| Projectの全版の本文とパラメーター宣言の合計 | 16 MiB |

共通テンプレートの数、版の数、合計の大きさにも、Projectと同じ上限を使う。

## MCP

`manifest_plan_manifest`、`manifest_apply_manifest`と、テンプレートのRPC（作成、版の追加、一覧、取得、削除、公開、取り消し）を公開する。`ManifestPlatformAdminService`のツールは、運用者向けのリスナーだけに出す。`apply`は実行前の確認が要る。サーバーストリーミングなので、`protomcp`は受け取った応答をまとめて1つの結果として返す（生存通知は除く）。

## CLIとConsole

- テンプレートの説明（最大1024文字、複数行）は、適用の前に要る準備を利用者に伝える。Consoleは改行を保って表示し、CLIは端末の制御文字を取り除く（一覧は1行にまとめる）。サービスの有効化の案内はマニフェストの種類から決めるので、実行時にだけ使うサービスは説明に書く。
- CLI: `minerva templates create|add-version|list|get|delete|publish|unpublish`。本文はファイルか標準入力（`minerva export`の出力も使える。`metadata.project`は取り除いて知らせる）。パラメーターは`--param 名前[:型][=既定値]`。
- Console: 適用の画面で、テンプレートを選んでパラメーターを入力する。本文は「テンプレートとして保存」できる。版の追加はCLIで行う。一覧は範囲を表示し、公開の前に、組織内から読めるようになる版の全文を見せる。
- Operator CLI: `minerva-operator templates create|add-version|list|get|delete`。Operator Console: 共通テンプレートの一覧、登録、版の追加、削除。
