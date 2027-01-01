# Secret Service 設計（`secret-admin`）

[control-plane-architecture.md](../architecture/control-plane-architecture.md)のテナント向けSecret管理の詳細設計。決定は[ADR-0153](../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)（accepted）。実装計画は[secret-service-implementation-todo.md](../todo/secret-service-implementation-todo.md)。

状態（2026-12-09）: 実装済み。Kindで実機確認した（残る項目は実装TODOを参照）。RPC単位の流れは[service-interactions/secret.md](../architecture/service-interactions/secret.md)。

## 1. スコープ

| 対象 | 扱い |
|---|---|
| `Secret`と不変の`SecretVersion`の管理、ソフトデリートと復元 | v1の対象 |
| 値の実行時読み出し（`AccessSecretVersion`）とWorkload Identity | v1の対象 |
| マスター鍵のローテーション（再暗号化） | v1の対象 |
| Project削除の連動、監査、レート制限、上限 | v1の対象 |
| Configからの参照（`secretRefs`）とインラインSecretの廃止 | v1の対象（7章） |
| Secret単位・Environment単位の権限の絞り込み | **v1は持たない**（4章） |
| Transit（`Encrypt`/`Sign`）、動的Secret、Podへのマウント・sidecar、外部KMS、自動ローテーションのスケジュール | 対象外（ADR-0153 Decision 11） |

## 2. サービス構成

| プロセス | 置き場所 | 責務 |
|---|---|---|
| `secret-admin`（`cmd/secret-admin`、`services/secret`） | Platformクラスタに1つ（2レプリカ以上可） | `SecretService`、`ServiceOperatorService`、削除済みSecretのパージ |
| Postgres（`db/secret`、`db/secretrepo`） | 共有Postgresの専用データベース | メタデータと暗号文 |

CRD・Reconciler・Kubernetes APIへのアクセスは持たない。値をK8sに置かない。サーバー側に値のキャッシュを持たないため、レプリカ間の無効化は要らない。

- 権限確認は`pkg/authz`（fail-closed）、拒否の監査は`pkg/permcheck`の`WithDeniedAudit`。
- 有効化は`OPT_IN`。依存は`iam`（HARD）のみ。`OnProjectServiceEnabled`で準備するものはない。
- 既定のポートは:8130（`SecretService`）と:8131（`ServiceOperatorService`、内部専用）。
- 設定: `SECRET_ADMIN_DATABASE_URL`、`SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF`（形式は`AI_ADMIN_SECRET_ENCRYPTION_KEY_REF`と同じ。他サービスの鍵と共有しない）、`SECRET_ADMIN_DELETE_GRACE`（既定168h）、上限の`SECRET_ADMIN_MAX_*`、レート制限の`SECRET_ADMIN_ACCESS_RATE_PER_SECOND`・`SECRET_ADMIN_ACCESS_BURST`、パージ間隔の`SECRET_ADMIN_PURGE_INTERVAL`（既定1h）。鍵が解決できなければ起動しない。

## 3. データモデル

```
secrets
  secret_id        TEXT PK            -- 不変。AADに使う
  project_id       UUID NOT NULL      -- 表記の揺れで削除の取りこぼしが出ないようにする
  name             TEXT NOT NULL
  description      TEXT
  labels           JSONB
  last_version     INTEGER NOT NULL   -- 採番用。減らない
  create_time / update_time
  delete_time      TIMESTAMPTZ NULL   -- ソフトデリート
  UNIQUE (project_id, name)           -- 削除済みもパージまで名前を占有する

secret_versions
  secret_id        TEXT FK ON DELETE CASCADE
  version          INTEGER
  state            TEXT               -- ENABLED / DISABLED / DESTROYED
  ciphertext       BYTEA NULL         -- DESTROYEDではNULL（CHECK制約で固定）
  nonce            BYTEA NULL
  key_id           TEXT NULL
  create_time / destroy_time
  PRIMARY KEY (secret_id, version)

secret_key_usage
  key_id           TEXT PK
  encryptions      BIGINT             -- 暗号化と同じトランザクションで加算

deleted_projects
  project_id       UUID PK            -- 削除フック後の作成を拒否する
  delete_time      TIMESTAMPTZ
```

### 上限（確定値。環境変数で変更可）

| 項目 | 値 | 超えたとき |
|---|---|---|
| 値のサイズ | 1〜65,536バイト | `INVALID_ARGUMENT` |
| ProjectあたりのSecret数（削除済み含む） | 1,000 | `RESOURCE_EXHAUSTED` |
| Secretあたりの`DESTROYED`でないバージョン数 | 100 | `RESOURCE_EXHAUSTED`（自動破棄はしない） |
| 削除の猶予期間 | 7日 | 経過後にパージ |

- `DESTROYED`を数えないのは、定期ローテーションが100回で止まらないようにするため。
- 数の確認と挿入は、Project単位のアドバイザリロックを取った1トランザクションで行う。
- 値はバイト列（`bytes`）。名前の規則は`pkg/resname`に合わせる。

### 状態と`latest`

- `ENABLED` ⇄ `DISABLED`は何度でも。`DESTROYED`は戻せず、暗号文・nonce・key_idを消す。
- `latest`（版の指定なし）は、**`ENABLED`のうち版番号が最大のもの**。不良な版を無効化すれば1つ前に戻る。該当がなければ`FAILED_PRECONDITION`。
- 版を明示して`DISABLED`/`DESTROYED`を指定した場合も`FAILED_PRECONDITION`。
- 削除済み（猶予中）のSecretは、読み出し・版の追加ともに`NOT_FOUND`。`ListSecrets`は`show_deleted`のときだけ返す。
- `AddSecretVersion`は冪等でない。再送すると版が増えるため、SDKは自動で再試行しない。

## 4. 認可

| RPC | 権限キー | tier（持つ基本ロール） |
|---|---|---|
| `GetSecret`、`ListSecrets`、`ListSecretVersions` | `secret.secrets.read` / `secret.secrets.read` | reader |
| `CreateSecret`、`UpdateSecret` | `secret.secrets.create` / `secret.secrets.update` | writer |
| `DeleteSecret`、`RestoreSecret` | `secret.secrets.delete` | writer |
| `AddSecretVersion` | `secret.versions.create` | writer |
| `EnableSecretVersion`、`DisableSecretVersion` | `secret.versions.update` | writer |
| `DestroySecretVersion` | `secret.versions.destroy` | writer |
| `AccessSecretVersion` | `secret.versions.access` | **admin（strategosのみ）** |

- ワークロードには事前定義ロール`secret.accessor`（`secret.versions.access`だけ）を、Workload Identityの紐付け先ServiceAccountにRoleBindingする。自動では付与しない（[ADR-0063](../adr/0063-workload-identity-federation-consolidated-in-iam.md)）。
- Owner（strategos）は値を読める。IAMは「自分が持たない権限は付与できない」ため、Ownerが持つことで`secret.accessor`を付与できる。IAMの変更は要らない。
- 事前定義ロール`iam.serviceaccounts.admin`だけでは、値は読めない。ServiceAccountの鍵の再発行とWorkload Identityの紐付けは、そのServiceAccountが所属Projectで持つ権限を呼び出し元もすべて持つ場合に限る（[IAM設計](iam-service-design.md)）。ただし、ロールを付ける**前**に鍵を受け取った人（作成者を含む）は、付けた後の権限を使える。
- writer（tactician）は値を読めないが、版の追加・無効化・破棄ができる。つまりアプリが読む値を差し替えたり、壊したりできる。
- **権限はProject単位**。`secret.versions.access`を持つ主体は、そのProjectの全Secretを読める。分けたい単位（本番と開発など）はProjectを分ける。後で絞り込む場合はIAMのRoleBindingにリソース条件を足す（別ADR）。Secret側に許可リストは持たない。

## 5. API

`paas.secret.v1.SecretService`: `CreateSecret`、`GetSecret`、`ListSecrets`、`UpdateSecret`（`update_mask`: `description`・`labels`）、`DeleteSecret`、`RestoreSecret`、`AddSecretVersion`、`ListSecretVersions`、`EnableSecretVersion`、`DisableSecretVersion`、`DestroySecretVersion`、`AccessSecretVersion`。

- 全リクエストが`project_id`を持ち、権限はそのProjectで確認する。`secret_id`だけで引かず、必ず`(project_id, secret)`で引く（他Projectは`NOT_FOUND`）。
- `AccessSecretVersion`は`(project_id, secret_name, version)`で指定する（`version`省略は`latest`）。応答は値と解決した版番号。ワークロードが名前で書けるようにするため、ここだけ名前で引く。
- 値を返すのは`AccessSecretVersion`だけ。POSTのみ（Connect GETにしない）。`Cache-Control: no-store`。
- `AccessSecretVersion`には主体ごとのレート制限（トークンバケットを新しく足す。`pkg/keyedlimit`は同時実行数の上限なので使えない。超過は`RESOURCE_EXHAUSTED`）。カウンタはレプリカごとで、全体の上限はレプリカ数倍になる。初期値は実測で決める。
- 一覧は`pkg/apipage`。

## 6. 暗号と鍵

- `pkg/secretbox`（AES-256-GCM、`Keyring`）を使う。
- AADは`("secret", project_id, secret_id, version)`を各部品の長さ付きでエンコードする。組み立ては`pkg/secretbox`の補助関数に置き、IAM・AI・Notificationの呼び出しも同じ関数に寄せる。**既存の暗号文は復号できなくなる**（pre-releaseのため移行しない。dev/Kindでは登録し直す）。
- ローテーション: 新しい鍵を有効にして旧鍵を残し、`secret-admin rotate-secret-key`で`secretbox.Rewrap`を実行する。比較交換で書くため、稼働中に実行できる。全行をメモリに載せないよう、キー順に分割して読み、バッチごとに`Rewrap`を呼ぶ。
- `secret_key_usage`の値をメトリクスに出し、1鍵あたり4,000万回で警告する（ADR-0153 Risks）。
- マスター鍵を失うと全Secretを復元できない。DBのバックアップとは別の場所に保管する。

## 7. Configからの参照

- `ConfigRevision`は`secretRefs: [{name(環境変数名), secret, version}]`を持つ。インラインの`secrets`は廃止した。`version`は必須で、`latest`は指定できない。
- 値はK8s Secretに展開してenvで渡す。**展開した値はetcdに載る**。etcdの保存時暗号化の前提（ADR-0078）は残る。
- `secretRefs`を使う主体には`secret.versions.access`が要る。これがないと、Configを書ける主体が任意のSecretをenvに出して読めてしまう。4章のtierでは、Owner以外のCIは`secret.accessor`の付与が要る。
- 解決は**ConfigRevisionの作成時**。config-adminが呼び出し元のトークンを転送して`AccessSecretVersion`を呼ぶ（[ADR-0113](../adr/0113-function-invoke-rpc-calls-public-endpoint-with-forwarded-caller-token.md)と同じ形）。権限の確認・監査・レート制限は呼び出し元に対して働き、内部向けの特権RPCは作らない。Deploy・自動Releaseは`secret`を呼ばない。
- 1つでも解決に失敗したら、ConfigRevisionもK8s Secretも作らない（fail-closed）。
- 参照した版を後で無効化・破棄しても、展開済みの値は消えない。漏えい時は、新しい版を参照するConfigRevisionを作って再デプロイする。

## 8. 監査

| action | 備考 |
|---|---|
| `secret.secrets.create` / `update` / `delete` / `restore` | `update`は`changed_fields` |
| `secret.versions.create` / `enable` / `disable` / `destroy` | 版番号を付ける |
| `secret.versions.access` | 成功ごとに1件。主体・Secret・解決した版。SDKのキャッシュに当たった利用は記録されない（記録するのは取得） |

- 拒否は`pkg/permcheck`が記録する。値と、値から導けるもの（長さ・ハッシュ）は載せない。
- `pkg/auditlog`は非同期で、キュー溢れや障害時に**欠落しうる**（[ADR-0048](../adr/0048-audit-log-ingest-without-broker.md)）。欠落はメトリクスで数える。読み出しを監査の成否に連動させない。

## 9. 脅威モデル

| 脅威 | 対策 | 残るリスク |
|---|---|---|
| 権限のない読み出し・他Projectの読み出し | RPCごとの権限確認（fail-closed）、`(project_id, …)`でのみ引く | ― |
| デプロイできる主体が、アプリ経由で読む | `secret.accessor`は明示の付与のみ | **付与済みアプリのコードを変更できる主体は、実質的に読める** |
| `secret.accessor`を持つServiceAccountになりすます（鍵の再発行、Workload Identityの紐付け） | 呼び出し元の保持権限で制限する。IAMの監査に残る | ロールを付ける前に発行された鍵と紐付けは有効なままなので、`secret.accessor`を付けるServiceAccountは、誰が作り、鍵を持つかを確認する |
| 同じProjectの別アプリが読む | Projectを分ける | 付与されたアプリはProjectの全Secretを読める |
| Config参照による権限の迂回 | 利用者の`secret.versions.access`を要求（7章） | 作成済みConfigRevisionは、Releaseを作れる主体（MCP経由を含む）が使える。`apply`はplanに参照先のSecretを表示する |
| 値がログ・トレース・メトリクス・エラーに出る | 値の型にログ出力を塞ぐラッパー、番兵値を使うテスト。`secret-admin`はRPCのメッセージサイズのメトリクスを出さない（値の長さが分かるため。Traefikのサービス単位のバイト数は残る） | 利用者のアプリ側の出力 |
| LLMへの値の流出 | `AccessSecretVersion`と`AddSecretVersion`はMCPツールにしない。`CreateConfigRevision`の`secret_refs`はMCPから指定できるが、値は`config`にだけ返る（[ADR-0156](../adr/0156-config-reads-secret-values-on-the-users-behalf-over-an-internal-rpc.md)） | デプロイできるエージェントは、アプリに値をログへ出させて読める。利用者がCLI出力を貼る |
| CLIの引数・シェル履歴 | 値は`--data-file`/stdinだけで受ける | ― |
| 暗号文を別の行へコピー | 長さ付きAAD | DBを書き換えられる者は版の状態を改変できる |
| マスター鍵とDBの両方の漏えい | 専用の鍵、DBと別の保管 | 鍵を持つPodの侵害で全件が復号される |
| 削除後の残存 | `DESTROYED`で暗号文を消す、猶予後と`OnProjectDeleted`で行を消す | DBのバックアップ・WALと、展開済みのK8s Secretに残る |
| 大量読み出し | 主体ごとのレート制限、監査 | レート内の継続的な持ち出し |

## 10. 未決事項

なし。レート制限の初期値と監査イベント量は、下の実測で決めた。

### レート制限と監査量の実測（2026-12-09、Kind、`secret-admin` 1レプリカ、値64バイト、同一主体）

| 条件 | 結果 |
|---|---|
| 15回/秒を60秒（制限内） | 907件すべて成功。ゲートウェイ経由の応答はp50 3ms、p99 4.5ms |
| 32並列で20秒の連打 | 成功は500件（バースト100＋20回/秒×20秒と一致）。`secret-admin`に届いた超過分は`RESOURCE_EXHAUSTED`になる。大半はその手前の、ゲートウェイの主体ごとの制限（100回/秒、バースト200）が429にする |
| `secret-admin`の資源 | 最大で約0.1CPU、約40MiB |
| 監査 | 成功した読み出しと記録の件数が一致（欠落なし）。ClickHouseのディスク上で1行あたり約74バイト（他の操作を含む平均） |

- 初期値は**20回/秒、バースト100のまま**にする。SDKは値を60秒キャッシュするので、1主体・1レプリカで約1,200個のPodが、時期をずらして60秒ごとに読んでも収まる。同じServiceAccountで100個を超えるPodが同じ秒に起動すると、超過分はバケットが20回/秒で回復するまで`RESOURCE_EXHAUSTED`になる。
- 監査量の目安: SDKで1つの値を読み続けるPodは1日1,440件（約0.1MB）。1主体が上限で読み続けると1日約173万件（約130MB/レプリカ）。
- 連打ではTraefikからiam-authzへのForwardAuthがポート枯渇（`cannot assign requested address`）で500を返した。ゲートウェイの全サービスに共通する挙動で、Secret Serviceの制限では防げない。

宣言的applyの`kind: Secret`（メタデータだけ）は追加した（[ADR-0130](../adr/0130-declarative-apply-with-names-field-mask-updates-and-etag.md)決定9）。

## 11. 利用者向けの注意（ガイドに書く）

- SDKは値をメモリに60秒キャッシュする（既定で有効。無効化できる）。ローテーションの反映は最大60秒遅れる。
- ローテーションは「版を追加→全アプリが新しい版を読んだことを確認→旧版を無効化→破棄」の順にする。
- 漏えい対応で版の無効化や権限の取り消しをしても、キャッシュ済みの値は最大60秒使える。SDKを使わないクライアントも、同じ程度のキャッシュを持つ。
