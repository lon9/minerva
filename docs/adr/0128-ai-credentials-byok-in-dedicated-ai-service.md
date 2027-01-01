# ADR-0128: サーバー側AIは専用の`ai`サービスで動かし、LLMのキーはテナントが持ち込む（BYOK）

**Date**: 2026-10-31
**Status**: accepted
**Deciders**: lon9, Claude

## Context

プラットフォームをAI駆動にしたい。最初のサーバー側AI機能は、デプロイ失敗の原因分析のような読み取り専用の診断である。次の制約がある。

1. **LLMの費用とキーをプラットフォームが負いたくない**。使用リソースを最小にする方針に反し、テナントごとの濫用対策や費用回収の仕組みも要る。クライアント側AI（利用者が自分のエージェントからMCP／CLI／SDKを使う）は、キーが利用者側にあるので追加実装が要らない。キーの保管が要るのは、サーバー側AIだけである。
2. **キーの保管には先例がある**。`pkg/secretbox`（AES-256-GCM、鍵の世代管理）と、IAM AdminのIdPクライアントシークレット（書き込み専用、空の更新は既存を保持、compare-and-swapによる再暗号化。[ADR-0120](0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)）である。ただし`Seal`／`Open`のAADは`key_id`だけで、別テナントの暗号文を自分の行にコピーされても復号できてしまう。IdPは運営者管理で顕在化しなかったが、テナントのキーでは問題になる。
3. **認可の仕組みがスコープごとに別である**。IAMのRBACはPROJECTスコープ専用（`role_bindings.project_id`決め打ち）、Organizationの認可はOrganization Service自身の`owner`／`member`（[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)）、Operatorは`platform_operators`とaccess tokenのclaim（[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)、[ADR-0049](0049-platform-status-via-access-token-claims.md)）。AIの資格情報は組織・プロジェクト・運営者のどれにも持たせたい。
4. 新しいサービスの組み込み方は決まっている。`PermissionSpecs`を宣言し`ServiceOperatorService.DescribeCatalog`を実装して、IAMの`InitializeServiceCatalog`で取り込む（[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)）。サービスのライフサイクル（`ALWAYS_ON`／`OPT_IN`）はその応答で宣言する（[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)）。

## Decision

1. **サーバー側AIは新しいサービス`ai`（`services/ai`、`cmd/ai-admin`）に置く**。キーの保管、解決、検証、LLM呼び出し、エージェントのループを、このサービスだけが担う。復号したキーは`ai`の外に出さない。
2. **LLMのキーはテナント（または運営者）が持ち込む（BYOK）**。プラットフォームが共有キーを用意することはしない。資格情報が無いスコープでは、サーバー側AIの機能が表示されないだけである。
3. **`AiCredential`リソース**を持つ。スコープは`OPERATOR`／`ORGANIZATION`／`PROJECT`。1スコープに1行。実行時の解決は**PROJECT → ORGANIZATION**の順で、`OPERATOR`は運営者向け機能専用でテナントのフォールバックには使わない。最初のリリースは`ORGANIZATION`だけを有効にしてよく、`PROJECT`の上書きは後から有効にする（データモデルは最初から両方を持つ）。組織が「プロジェクトでの上書き」を禁止する設定は設けない。
4. **キーは`pkg/secretbox`で暗号化してPostgresに保存する**。書き込み専用（応答にもログにも出さない）、更新時に空なら既存を保持する、という動作はIdPのクライアントシークレットと同じにする。次の3点を変える。
   - `Seal`／`Open`にAAD（追加認証データ）を渡せるようにし、`ai`は`scope／scope_id／credential_id／用途`を入れる。暗号文を別の行へコピーしても復号に失敗する。IdPの呼び出しは`idp／provider_id`を渡すよう直す。
   - 再暗号化（rewrap）をIdP専用の実装から、テーブルに依存しない共通の処理に直す。
   - マスター鍵の参照は`ai`専用にする（`AI_SECRET_ENCRYPTION_KEY_REF`）。IAMの鍵とは分け、漏えいの影響範囲を分ける。
5. **権限**は次のとおり。

   | スコープ | 管理 | 備考 |
   |---|---|---|
   | PROJECT | `ai.credentials.read`／`write`／`delete`（tier=admin） | IAMの権限キー |
   | ORGANIZATION | Organization Serviceの`owner`のみ | `OrganizationPlatformAdminService.CheckMembership`の応答に`role`を足して確認する |
   | OPERATOR | `is_operator` claim | Operator Consoleからのみ |

   AI機能の実行は`ai.use`（tier=writer、viewerはトークン費用を使えない）、使用量の参照は`ai.usage.read`（tier=reader）。組織のキーを使う側に組織の権限は要らず、プロジェクトの`ai.use`だけで足りる。
6. **サービスのライフサイクルは`OPT_IN`**とする。プロジェクトが有効化するまで`ai`の権限は評価に出ない（[ADR-0100](0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)）。AIを使わないテナントには権限の面が出ず、プロジェクト単位のオン・オフにもなる。依存は`iam`（`HARD`）。
7. **プロバイダは2種類のアダプタ**で始める。`openai_compatible`（`base_url`を指定。OpenAI、Azure OpenAI、Gemini互換、vLLM、Ollamaなど）と`anthropic`。BedrockとVertex AIは必要になってから足す。ライブラリ`pkg/llm`が正規化インターフェース（ツール使用、ストリーミング、使用量、エラー）とモデルのCapabilityマトリクスを持つ。ツール使用に対応しないモデルは、登録時に警告する。
8. **登録時に疎通を検証し、失敗したら保存しない**。`base_url`は`https`のみで、名前解決後のIPがループバック、リンクローカル、プライベート、メタデータアドレスなら拒否する（SSRF対策。開発用に例外フラグを置く）。`api_key`は4KiB以下。
9. **安全弁**: スコープごとの1日のトークン上限（ハード上限を初期から持つ）と、1回の実行のステップ数・トークン数の上限。上限超過は実行を止める。BYOKでもエージェントの暴走は利用者の費用になる。
10. **AIは利用者本人のトークンで他サービスを呼ぶ**（on-behalf-of）。AI自身が追加の権限を持たない。ツール層はMCPに統一し、ツールの呼び出しは利用者の権限で認可される。
11. **監査**: 資格情報の作成・更新・削除・有効化・無効化・検証失敗、およびAI機能の利用（機能名、プロバイダ、モデル、入出力トークン数）を記録する。キー値は記録しない。

## Alternatives Considered

### Alternative 1: オペレーターがキーを用意し、全テナントで共有する
- **Pros**: テナントの導入の手間がない
- **Cons**: 費用をプラットフォームが負い、回収の手段がない。1テナントのエージェントのループが全員の予算を食うので、テナント別の上限、公平なスケジューリング、不正利用の検知を自前で作ることになる。テナントのログを運営者のキーで外部に送る責任も生じる
- **Why not**: 省リソース優先の方針に反し、運営の責務が大きすぎる。将来「お試し枠」が要るなら別のADRで足せる

### Alternative 2: 既存のSecretStore（K8s Secret）にキーを置く
- **Pros**: 実装が既にある（`services/config`）
- **Cons**: 「Podに渡す値」向きの仕組みで、スコープ検索、一覧、存在確認、使用量との結合が不便。etcdの暗号化が前提になる
- **Why not**: Postgresを持つサービスに`secretbox`で置くほうが素直で、IdPの先例にも沿う

### Alternative 3: 既存のサービス（IAM Admin、Project Service）に相乗りする
- **Pros**: 新しいサービスを増やさない
- **Cons**: 復号したキーが関係のないサービスに載る。LLM呼び出しという長時間・外部依存の処理が、認可の中枢や基盤サービスに混ざる
- **Why not**: キーの境界と障害の境界を`ai`に閉じ込めるため、専用サービスにする

### Alternative 4: OrganizationのスコープをIAMのRBACに追加する
- **Pros**: 権限の仕組みが1つに揃う
- **Cons**: `role_bindings`、`pkg/rbac`、`iam_authz.proto`、キャッシュキーに新しいスコープ軸が要る（[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)がすでに却下した案）
- **Why not**: 組織のキー管理のためだけにIAM本体を変えるコストが見合わない

### Alternative 5: 1スコープに複数の資格情報を持たせ、機能ごとに使い分ける
- **Pros**: 機能ごとに別のキー・モデルを使える
- **Cons**: 解決ルール、UI、上限の管理が複雑になる
- **Why not**: 初期要件はモデルの`fast`／`smart`の2段で足りる。必要になってから足す

## Consequences

### Positive
- LLMの費用とキーをプラットフォームが負わず、省リソース方針に沿う
- 復号したキーが`ai`の外に出ない。`secretbox`のAADにより、行のコピーによるキーの流用を防げる
- 既存の登録の仕組み（ADR-0029／0075）と`OPT_IN`により、AIを使わないテナントへの影響がない
- クライアント側AIは何も足さずに使える

### Negative
- 新しいサービス（`cmd/ai-admin`、DB、Helm、Procfile、`dev-bootstrap.sh`）を運用する
- テナントはキーを登録するまでサーバー側AIを使えない
- 管理の認可が3か所（IAM、Organization、Operator claim）に分かれる
- `secretbox`の`Seal`／`Open`のシグネチャ変更で、IdPの呼び出しも直す（リリース前なので互換性の問題はない）
- `CheckMembership`の応答変更で、既存の呼び出し元（Project Service、IAM Admin）を直す

### Risks
- **データの流出**: ログやエラー文にはシークレットや個人情報が混ざり得る。LLMに送る前にマスクし、機能ごとにオプトインにして、送ったカテゴリを監査に残す
- **プロンプトインジェクション**: ワークロードのログは攻撃者が書ける。読み取り専用のツールを既定にし、書き込みと破壊的操作は`ai`に実行させない（設計書§10）
- **カスタム`base_url`のSSRF**: 検証を登録時だけでなく呼び出し時にも行う（DNSリバインディング対策に、接続先IPを検証してから接続する）
- **プロバイダごとの品質差**: ツール使用の信頼性はモデルで違う。動作確認したモデルだけを「対応」と表示し、それ以外は「互換だが未検証」とする

## 未決事項

- ~~OPT_INの使い勝手~~ 2026-10-31に決定: 仕組みは変えず、組織キーが登録済みで未有効のプロジェクトにはConsoleで有効化の導線を出す
- プロジェクトの上書きを有効にする時期（組織キーのみで始める）
- 埋め込み（ドキュメントRAG）に使うプロバイダとモデルの扱い（Phase 2以降）

## Related

[ADR-0017](0017-operator-authority-separated-from-tenant-rbac.md)、[ADR-0029](0029-permission-tier-and-pull-based-catalog-registration.md)、[ADR-0058](0058-organization-service-membership-and-mandatory-project-scope.md)、[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)、[ADR-0100](0100-service-enablement-masks-effective-permissions-with-distinct-deny-reason.md)、[ADR-0120](0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)（`secretbox`の先例）。設計は[ai-service-design.md](../design/ai-service-design.md)。
