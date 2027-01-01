# Secret

最終確認: 2026-12-09（`feat/secret-service` ブランチの `97aa50fa` 時点のコード）

Secret Service（`secret-admin`）と、値を読むワークロード・Config Service の連携を図にします。
共通の認証・認可・記録は [00-common-flows.md](./00-common-flows.md) を参照します。設計は [secret-service-design.md](../../design/secret-service-design.md)、決定は [ADR-0153](../../adr/0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md) です。

## 先に押さえる構造

- 正本は `secret-admin` 専用の Postgres データベースです。値は `pkg/secretbox` で暗号化して保存します。CRD・Reconciler・Kubernetes API へのアクセスはありません。
- **値を返すのは `AccessSecretVersion` だけ** です。サーバー側に値のキャッシュはありません。SDK はメモリに 60 秒キャッシュします。
- `secret-admin` が呼ぶ他のサービスは IAM Authz と audit-writer だけです（audit-writer への送信に使うトークンは Hydra から取得します）。通知は送りません。
- Environment を持たないので、ワークロードクラスタの振り分け（共通 E）はありません。

## RPC 一覧

### `SecretService`（テナント向け）

| RPC | 認可（permission_key） | 図 |
|---|---|---|
| AddSecretVersion | `secret.versions.create` | [あり](#版の追加) |
| AccessSecretVersion | `secret.versions.access` | [あり](#値の読み出し) |
| DeleteSecret / RestoreSecret | `secret.secrets.delete` | [あり](#削除復元パージ) |
| CreateSecret / UpdateSecret | `secret.secrets.create` / `secret.secrets.update` | 表のみ |
| EnableSecretVersion / DisableSecretVersion | `secret.versions.update` | 表のみ |
| DestroySecretVersion | `secret.versions.destroy` | 表のみ（暗号文を消す。戻せない） |
| GetSecret / ListSecrets / ListSecretVersions | `secret.secrets.read` / `secret.secrets.read` / `secret.secrets.read` | 表のみ |

権限は Project 単位です。`secret.versions.access` は admin tier で、ワークロードには事前定義ロール `secret.accessor` を明示的に付与します。

### `ServiceOperatorService`（内部、:8131）

| RPC | 認可 | 内容 |
|---|---|---|
| DescribeCatalog | Operator または信頼済みサービス | 権限キー、`secret.accessor`、`OPT_IN`、依存は `iam` のみ |
| OnProjectServiceEnabled | 信頼済みサービス | 準備するものはない |
| OnProjectDeleted | 信頼済みサービス | [Project の全 Secret を消す](#project-削除時の後始末) |

## 版の追加

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant SA as secret-admin
    participant PG as Postgres
    participant AW as audit-writer

    C->>SA: AddSecretVersion(project, secret_id, data)<br/>(Traefik 経由、共通 A)
    SA->>SA: 共通 B (secret.versions.create)
    SA->>SA: サイズ検証 (1 バイト以上、上限まで)
    SA->>PG: 1 トランザクション: 版の採番、上限確認、<br/>暗号化した値の挿入、secret_key_usage の加算
    SA-)AW: 監査 secret.versions.create (版番号のみ)
    SA-->>C: SecretVersion (値は返さない)
```

- 冪等ではありません。再送すると版が増えるので、SDK は自動で再試行しません。
- 暗号の AAD は Project・Secret・版を含みます。暗号文を別の行へ写すと復号できません。

## 値の読み出し

ワークロードは Workload Identity で得たトークンを使います（交換の流れは [iam.md](./iam.md)）。

```mermaid
sequenceDiagram
    autonumber
    participant W as ワークロード / 利用者
    participant T as Traefik (public)
    participant SA as secret-admin
    participant AZ as iam-authz
    participant PG as Postgres
    participant AW as audit-writer

    W->>T: AccessSecretVersion(project_id, secret_name, version)
    T->>SA: 共通 A
    SA->>AZ: CheckPermission (secret.versions.access)
    alt 権限なし / 確認できない
        SA-)AW: 拒否の監査 (名前の形式が正しければ名前と版)
        SA-->>W: 拒否
    end
    SA->>SA: 主体ごとのレート制限 (既定 20 回/秒、バースト 100)
    alt 超過
        SA-->>W: ResourceExhausted
    end
    SA->>PG: (project, name, version) で引く<br/>version 省略は ENABLED の最大版
    alt 版が ENABLED でない
        SA-->>W: FailedPrecondition
    end
    SA->>SA: 復号
    SA-)AW: 監査 secret.versions.access (名前と解決した版)
    SA-->>W: 値と版 (Cache-Control: no-store)
```

- レート制限のカウンタはレプリカごとです。
- 監査は非同期で、記録の失敗は読み出しの結果を変えません（ADR-0048）。
- Config の `secret_refs` は、同じ RPC を呼び出し元のトークンで呼びます（[config.md](./config.md#createconfigrevision)）。

## 削除・復元・パージ

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant SA as secret-admin
    participant PG as Postgres

    C->>SA: DeleteSecret
    SA->>PG: delete_time を記録 (ソフトデリート)
    Note over SA,PG: 以降の読み出しは NotFound。名前は占有したまま
    opt 猶予 (既定 7 日) の間
        C->>SA: RestoreSecret
        SA->>PG: delete_time を消す
    end
    loop Maintainer (PURGE_INTERVAL ごと、既定 1 時間)
        SA->>PG: 猶予を過ぎた行を 100 件ずつ DELETE (SKIP LOCKED)
        SA->>PG: 鍵ごとの暗号化回数を確認 (4,000 万回で警告ログ)
    end
```

- 版は `ON DELETE CASCADE` で一緒に消えます。
- パージは全レプリカが走らせて構いません。他のレプリカが掴んだ行は飛ばします。

## Project 削除時の後始末

```mermaid
sequenceDiagram
    autonumber
    participant PA as project-admin
    participant SA as secret-admin (:8131)
    participant PG as Postgres

    PA->>SA: OnProjectDeleted(project_id)
    SA->>SA: 信頼済みサービスか検査
    loop 残りがなくなるまで
        SA->>PG: deleted_projects に記録し、Secret を区切って削除
    end
    alt 失敗
        SA-->>PA: STATUS_FAILED と理由 (Project Service が再試行)
    else 成功
        SA-->>PA: STATUS_DONE
    end
```

猶予はありません。`deleted_projects` の記録により、削除後に届いた作成は拒否します。

## マスター鍵のローテーション

RPC ではなく、`secret-admin rotate-secret-key` サブコマンドです。使うのは Postgres と鍵だけで、サーバーの稼働中に実行できます。有効な鍵（指定の先頭）で暗号化されていない版を 200 件ずつ読み、比較交換で書き直します。復号できない行は飛ばして報告します。手順は [RUNBOOK](../../guides/runbook/managed-services.md#secret-service-operations) を参照します。

## 根拠

| 内容 | 場所 |
|---|---|
| RPC ハンドラ、認可、レート制限の適用、エラー写像 | `services/secret/connect_server.go` |
| 版の追加と読み出し | `services/secret/service.go`（`AddVersion`、`Access`） |
| レート制限 | `services/secret/ratelimit.go` |
| パージと鍵の使用回数 | `services/secret/maintenance.go` |
| ServiceOperator とライフサイクル宣言 | `services/secret/service_operator_server.go` |
| 権限キーと事前定義ロール | `services/secret/permissions.go` |
| 削除の SQL | `db/secretrepo/repository.go`（`PurgeDeleted`、`DeleteProjectBatch`） |
| 配線と鍵のローテーション | `cmd/secret-admin/main.go`、`rotate_secret_key.go` |
