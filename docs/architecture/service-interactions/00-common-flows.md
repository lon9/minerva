# 共通フロー

最終確認: 2026-11-21（main の `216d905a` 時点のコード）

ほぼすべての RPC が通る処理を、ここで 1 回だけ説明します。サービス別のファイルは、これらを参照します。

| 記号 | 内容 |
|---|---|
| [共通 A](#共通-a-認証-forwardauth) | Traefik が JWT を検証し、呼び出し元をヘッダーに載せる |
| [共通 B](#共通-b-テナント-rpc-の認可-checkpermission) | サービスが IAM Authz に権限を問い合わせる |
| [共通 C](#共通-c-信頼済みサービス専用-rpc) | サービス間の内部 RPC を、呼び出し元の claim で判定する |
| [共通 D](#共通-d-監査ログと通知の記録) | 監査ログと通知を、応答を待たずに送る |
| [共通 E](#共通-e-ワークロードクラスタの振り分け) | Environment を持つ RPC を、その Project のワークロードクラスタへ向ける |

## 共通 A: 認証 (ForwardAuth)

クライアントのリクエストは Traefik で認証されます。通常のテナント RPC では、各サービスは JWT を検証せず、Traefik が付けたヘッダーを信頼します。ただし Operator や信頼済みサービスの権限で認可する listener は、ヘッダーが Bearer と一致することを再検証します（[共通 C](#共通-c-信頼済みサービス専用-rpc)）。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント<br/>(Console / CLI / SDK)
    participant T as Traefik
    participant A as iam-authz<br/>(ForwardAuth)
    participant H as Hydra
    participant S as 対象サービス<br/>(例: project-admin)

    C->>T: RPC (Authorization: Bearer JWT)
    T->>A: ForwardAuth (Authorization ヘッダーを転送)
    A->>H: JWKS 取得 (鍵はキャッシュ)
    H-->>A: 公開鍵
    A->>A: JWT 検証 → principal 判定
    alt 検証失敗 / Bearer 無し
        A-->>T: 401
        T-->>C: 401
    else 成功
        A-->>T: 200 + X-Minerva-Principal-* ヘッダー
        T->>S: RPC (X-Minerva-Principal-* を付与)
        S-->>T: 応答
        T-->>C: 応答
    end
```

付与されるヘッダー（`services/iam/authz/forwardauth/handler.go`）:

| ヘッダー | 意味 |
|---|---|
| `X-Minerva-Principal-Type` / `X-Minerva-Principal-Id` | 呼び出し元（user か service_account）と ID。必須 |
| `X-Minerva-Principal-Client-Id` | OAuth2 クライアント ID（あれば） |
| `X-Minerva-Principal-Operator` | プラットフォーム Operator なら `true` |
| `X-Minerva-Principal-Trusted-System-Service` | 信頼済みサービスなら `true`。あわせて `-Service-Name` と `-Service-Group` |

- サービス側は `pkg/caller` の `FromHeaders` でこれを `Caller` に戻す（`pkg/caller/caller.go`）。リクエストのフィールドから呼び出し元を決めることはしない。
- public entryPoint の ForwardAuth は JWT 検証だけで、権限の判定はしない。権限は共通 B でサービス内部が行う。
- internal entryPoint でも JWT 検証だけで、権限の代わりに共通 C の claim で判定する。
- Traefik を通らない経路もある。`organization-admin`、`audit-writer`、`notification-worker` は自分宛の Bearer を自分で JWKS 検証する（[control-plane-architecture.md](../control-plane-architecture.md) 2.2）。

## 共通 B: テナント RPC の認可 (CheckPermission)

プロジェクトに属する RPC は、ハンドラの先頭で `requirePermission` を呼びます。

```mermaid
sequenceDiagram
    autonumber
    participant S as サービス<br/>(例: project-admin)
    participant N as iam-nodeagent<br/>(同一ノードの UDS)
    participant Z as iam-authz
    participant V as Valkey (L2)
    participant P as Postgres (L3)

    S->>S: caller.FromHeaders → principal
    S->>N: CheckPermission(project_id, principal, permission_key)
    alt Node Agent が Unavailable
        S->>Z: 同じ RPC を直接 gRPC で再試行
        Z-->>S: 判定
    else
        N->>Z: 転送
    end
    Z->>Z: 無効化された principal か確認 (deactivated)
    Z->>V: 実効権限を取得 (project_id, principal)
    alt L2 ヒット
        V-->>Z: 実効権限 (bitmask)
    else L2 ミス
        Z->>V: 世代 (generation) を取得
        Z->>P: RoleBinding / グループ祖先 / Role を取得
        Z->>Z: 実効権限を計算 → Project 状態と<br/>サービス有効化を反映
        Z->>V: 世代付きで書き戻し (失敗は無視)
    end
    Z->>Z: permission_key をカタログで引いて判定
    Z-->>S: allowed / denied (+ 理由)
    alt denied または検査自体のエラー
        S-->>S: PermissionDenied を返す (fail-closed)
    end
```

押さえておく点:

- **fail-closed**: エラー（Node Agent と IAM Authz の両方が不達でも）は拒否として扱う。詳細はログに出し、呼び出し元には返さない（`pkg/permcheck/permcheck.go`、`services/project/connect_server.go`）。
- **フォールバックの条件**: Node Agent が `Unavailable` のときだけ、IAM Authz へ直接つなぎ直す。それ以外のステータスは「答え」として扱う（`pkg/authz/client.go`）。
- **キャッシュ**: L2 は Valkey の実効権限。L3 は Postgres から再計算。L2 の障害は判定に影響せず、L3 に落ちるだけ（`services/iam/authz/service.go`）。
- **拒否の監査**: 権限不足で拒否された場合は、ガードが `outcome=denied` の監査イベントを記録する。IAM Authz の障害による拒否は記録しない。
- **オプトインサービス**: 権限を持っていても、対象サービスがプロジェクトで有効化されていなければ拒否される。理由は「サービス未有効化」として区別される（ADR-0100）。
- **例外**: `organization-admin` は IAM Authz を呼ばず、自分の `organization_members` で判定する（ADR-0058）。

## 共通 C: 信頼済みサービス専用 RPC

サービス間の内部 RPC（`*PlatformAdminService`、`ServiceOperatorService` など）は、権限ではなく呼び出し元の種別で判定します。

```mermaid
sequenceDiagram
    autonumber
    participant X as 呼び出し元サービス<br/>(例: project-admin)
    participant H as Hydra
    participant T as Traefik (internal)
    participant A as iam-authz (ForwardAuth)
    participant Y as 呼び出される側<br/>(例: iam-admin)

    X->>H: Client Credentials Grant (自身の SA として)
    H-->>X: アクセストークン
    X->>T: RPC (Bearer)
    T->>A: ForwardAuth
    A-->>T: 200 + Trusted-System-Service: true<br/>+ Service-Name / Service-Group
    T->>Y: RPC (Bearer + ヘッダー付き)
    Y->>Y: caller.Reverify (ヘッダーが Bearer の claim と一致するか)
    Y->>Y: caller.RequireTrustedSystemService()
    alt 信頼済みでない
        Y-->>X: PermissionDenied
    else
        Y-->>X: 応答
    end
```

- **ヘッダーの再検証**。Operator / 信頼済みサービスの判定は、Traefik 経由だけでなくクラスタ内の Pod からも直接届きうる。Pod がヘッダーを自分で書いて身分を偽れないよう、status listener は `ReverifyInterceptor` で、ヘッダーの principal・Operator・信頼済みサービス・サービス名・グループが Bearer の署名済み claim と一致することを確かめる。不一致や Bearer 無しは `Unauthenticated`。検証器は `<PREFIX>_JWKS_URL` / `_JWT_ISSUER` / `_JWT_AUDIENCE` が揃わないと起動しない（`pkg/caller/reverify.go`、`pkg/statusauth/statusauth.go`、ADR-0141、IMP-69）。
- 信頼済みサービスは IAM の `trusted_system_services` に Operator が登録したサービスアカウント（ADR-0025）。
- RPC ごとの許可サービス表（既定拒否）で、`Service-Name` を絞る方式も使う（`pkg/caller/binding.go`。IAM、Project、Organization、Manifest などの Platform 系に適用。各サービスの `platform_binding.go`）。
- 経路は混在している。Traefik の internal entryPoint を通るもの、固定アドレスへ直接 gRPC するもの、IAM のサービスカタログの `operator_endpoint` を動的に dial するものがある。サービスごとの違いは [control-plane-architecture.md](../control-plane-architecture.md) 2.3 を参照。

## 共通 D: 監査ログと通知の記録

監査ログと通知は、RPC の応答を遅らせず、失敗させません。ブローカーは使いません（ADR-0048、ADR-0053）。

```mermaid
sequenceDiagram
    autonumber
    participant S as サービス<br/>(ハンドラ)
    participant AC as pkg/auditlog Client<br/>(プロセス内キュー)
    participant PC as pkg/platformevents Client<br/>(プロセス内キュー)
    participant W as audit-writer
    participant NW as notification-worker
    participant CH as ClickHouse
    participant PG as Postgres

    S->>AC: Record(監査イベント)
    AC-->>S: 即時 return (エラーなし)
    S->>PC: Record(通知イベント)
    PC-->>S: 即時 return (エラーなし)
    S-->>S: RPC の応答を返す

    loop バックグラウンド (バッチ + 指数バックオフ)
        AC-)W: AuditIngest (Bearer: 自身の SA)
        W->>CH: ホット層へ書き込み
        PC-)NW: ingest (Bearer: 自身の SA)
        NW->>PG: notification_events / recipients
    end
```

押さえておく点:

- `Record` は呼び出し元をブロックせず、エラーも返さない。キューが満杯のときはイベントを捨てる。これは許容した欠損で、drop メトリクスで数える（`pkg/auditlog/client.go`）。
- 監査ログは、キューが満杯でも denied と error のイベントを優先して残す。通知は単純な FIFO で、満杯なら古いものから捨てる（`pkg/platformevents/client.go`）。
- 失敗したバッチは、writer が応答するまで再送する。
- 送信側のサービスは、書き込み用の資格情報を Hydra から Client Credentials で取得する。
- 通知は `notification-worker` が Postgres に書き、`notification-admin` が `LISTEN/NOTIFY` で受けて `WatchNotifications` に流す（詳細は [audit-notification.md](./audit-notification.md)）。

## 共通 E: ワークロードクラスタの振り分け

Environment を持つ RPC を受けるサービスは、書き込み先の Kubernetes API を、その Environment が載っているワークロードクラスタに向けます（ADR-0097）。
対象は application-admin、release-admin、build-admin、config-admin、database-admin、function-admin です。これらは DB を持たないので、リクエストごとに project-admin へ「この Environment はどのクラスタか」を聞きます。

```mermaid
sequenceDiagram
    autonumber
    participant C as クライアント
    participant S as 対象サービス<br/>(例: config-admin)
    participant PA as project-admin<br/>(ProjectService)
    participant K as ワークロードクラスタ<br/>(kube API)

    C->>S: RPC (project_id, environment_id を持つ)
    S->>S: ClusterInterceptor が「クラスタ解決関数」を ctx に付ける (まだ呼ばない)
    S->>S: 共通 B (認可は project_id に対して)
    S->>S: 最初の kube 呼び出しでクラスタ解決が必要になる
    S->>PA: GetEnvironment(project_id, environment_id)<br/>Hydra token・直接 gRPC
    PA-->>S: cluster_id (プロセス内でキャッシュ)
    alt Environment が無い / 別 Project のもの
        S-->>C: NotFound
    end
    S->>K: 該当クラスタの CRD / Secret を操作
```

- **解決は認可の後**。解決関数は ctx に付けるだけで、最初の kube 呼び出しまで走らない。権限のない呼び出し元に、Environment の有無を探らせないため。
- **キャッシュ**。Project のクラスタは作成後に変わらないので、見つかった `cluster_id` はプロセスの寿命のあいだ覚える。失敗はキャッシュしない（直後に作られた Environment が見つかる）。呼び出し元の ctx が終わったことによる失敗は、そのリクエスト内でも覚えない。
- **対象は `project_id` と `environment_id` の両方を持つリクエストだけ**。持たないリクエストは、クラスタが 1 つだけの構成ならそのクラスタに向き、複数なら解決に失敗する。
- **存在しない Environment は K8s の NotFound に写像**する。オブジェクトが無い場合と区別がつかず、呼び出し元は Environment の有無を知れない。
- **各サービス別の表の「他サービス呼び出し」には、この問い合わせを含めない**。
- バックグラウンドの処理（GC、収集など）はリクエストが無いので、クラスタを 1 つずつ指定して回る（例: [config.md](./config.md#deleteconfigrevision-と-gc)）。

## 根拠

| 内容 | 場所 |
|---|---|
| ForwardAuth ハンドラ | `services/iam/authz/forwardauth/handler.go` |
| Caller の復元 | `pkg/caller/caller.go` |
| 権限ガード | `pkg/permcheck/`、`services/project/connect_server.go` |
| Node Agent → IAM Authz のフォールバック | `pkg/authz/client.go` |
| 実効権限の解決とキャッシュ | `services/iam/authz/service.go` (`resolveEffective`) |
| 監査ログ client | `pkg/auditlog/client.go` |
| 通知 client | `pkg/platformevents/client.go` |
| クラスタの振り分け | `pkg/kubeclient/interceptor.go`、`pkg/kubeclient/cluster_lookup.go`、`pkg/kubeclient/routed.go` |
