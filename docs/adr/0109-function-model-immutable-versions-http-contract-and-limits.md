# ADR-0109: Functionは不変のFunctionVersionを切り替えるモデルとし、HTTP契約・同時実行・タイムアウトを固定する

**Date**: 2026-10-12
**Status**: accepted
**Deciders**: lon9, Claude

## Context

FaaSの利用者モデルを決める必要がある。論点は、(1) デプロイ単位と履歴の持ち方、(2) 関数の呼び出し契約、(3) ソースからのビルド、(4) 同時実行・タイムアウト・スケールの上限、(5) 認証。CaaSはReleaseを不変とし、`activeReleaseRef`の書き換えでPromote/Rollbackを表す（[application-execution-design.md](../design/application-execution-design.md) 3.4）。既定ホスト名は[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)、Projectに閉じた非公開Applicationは提供しない方針。

## Decision

### 1. モデル: `Function`（可変）と`FunctionVersion`（不変）

- `Function`は名前・`slug`・スケール設定・タイムアウト・同時実行数・`activeVersionRef`を持つ可変CRD
- `FunctionVersion`は`buildRef`・起動定義（`command`/`args`/`env`）・`configRef`・`entryPoint`を持つ作成後不変のCRD（CELの`self == oldSelf`）。デプロイは新しいVersionの作成、切り替えとRollbackは`activeVersionRef`の書き換えで表す。Releaseと同じ作法で、Knative側のRevisionに依存しない履歴をCRDに持つ
- Versionごとのトラフィック分割（canary）はv1で設けない。新Versionは、Knativeが準備完了にした後に全トラフィックを受ける。失敗したVersionは`activeVersionRef`が旧Versionのまま`Degraded`になる
- 保持はReleaseと同じ（`activeVersionRef`と直近10件、[ADR-0083](0083-release-build-retention-gc-and-build-limits.md)。FunctionVersionが参照するBuildは削除しない）

### 2. 呼び出し契約: HTTPのみ（v1）

- 関数は環境変数`PORT`でHTTPを待ち受けるコンテナで、1リクエスト1応答。HTTPS終端とホスト名はプラットフォームが担う
- ソースからのビルドは、Functions Framework契約（関数名を環境変数で指定し、フレームワークがHTTPサーバーを起こす）に対応するBuildpacksを`Build`で使う。ランタイムは Node.js・Python・Go を対象とし、対応するbuilderの有無はスパイクで確認する。`Build`に`buildEnv`（ビルド時の環境変数。例: 関数名）を追加する。任意のコンテナイメージ（`source.type=image|git|tarball`）もそのまま使える
- CloudEventsのバインディング（`ce-*`ヘッダー）の解釈はフレームワークの責務で、プラットフォームは本文とヘッダーを素通しする

### 3. 同時実行・タイムアウト・スケールの既定と上限

| 項目 | 既定 | 上限 | 備考 |
|---|---|---|---|
| `concurrency`（インスタンスあたりの同時リクエスト） | 1 | 100 | 既定1は、利用者のコードがスレッドセーフでなくてよいFaaSの標準的な意味。引き上げは利用者の選択 |
| `timeoutSeconds` | 30 | 300 | Knativeの`max-revision-timeout`とTraefikのタイムアウトを上限に合わせる |
| `minInstances` | 0 | 10 | 0がscale-to-zero。1以上でコールドスタートを避ける（常駐の分だけQuotaを使う） |
| `maxInstances` | 10 | 100 | Environmentの`ResourceQuota`（pods・cpu・memory）が最終防壁 |
| `resources` | Applicationと同じ形（requests/limits） | LimitRangeに従う | queue-proxyサイドカー分もQuotaを使うため、LimitRangeで既定値を与える |

アイドルでの縮退は、プラットフォーム共通の猶予時間（Knativeの`scale-to-zero-grace-period`、既定30秒）で決め、Functionごとには持たない。

### 4. 認証: [ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)で置き換え

当初は「v1は公開のみ」としたが、呼び出し認証は[ADR-0111](0111-function-invocation-auth-iam-default-via-forwardauth.md)で決める（既定`IAM`、`PUBLIC`は明示的に選ぶ）。Functionの既定ホスト名のエンドポイントは`apps` entryPointで公開し、`IAM`モードのときだけper-routerのForwardAuthを付ける。

### 5. ホスト名・Workload Identityの共有

- 既定ホスト名は`<slug>-<hash>.<apps-domain>`で、`slug`の一意性とホスト名の衝突検査は**ApplicationとFunctionを通して**行う（label `paas.dev/hostname`を共通のキーにする）。`hash`の入力は`function_id`
- Function用のK8s ServiceAccountとprojected tokenも、Applicationと同じく自動生成する（既定は無権限、[ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)）

## Alternatives Considered

### Alternative 1: Knative Revisionをそのまま履歴にする（FunctionVersion CRDを持たない）
- **Pros**: CRDが1つ減る
- **Cons**: Revisionの保持はKnativeの設定に依存し、CRDが正（ADR-0003・ADR-0082）という原則が崩れる。etcdのバックアップからの復旧で履歴が戻らない
- **Why not**: CaaSと運用の作法を揃える方が、利用者にも運用者にも一貫する

### Alternative 2: `concurrency`の既定を高く（例: 80）
- **Pros**: インスタンス数が減りリソース効率が良い
- **Cons**: スレッドセーフを前提にしたコードでないと壊れ、FaaSの利用者の期待（1リクエスト1実行）と異なる
- **Why not**: 既定は安全側にし、引き上げを利用者の選択にする

### Alternative 3: 独自のランタイム形式（zipとハンドラ関数だけ）
- **Pros**: 利用者の手間が最小
- **Cons**: 言語ごとのランタイム・依存解決・サンドボックスを自前で保守する
- **Why not**: Build（Buildpacks/BuildKit）の再利用（ADR-0064）が前提で、Functions Framework契約なら既存のBuildで足りる

## Consequences

### Positive
- CaaSと同じ作法（不変Version・参照の切り替え・保持GC）で、運用と実装を再利用できる
- 公開のみ・HTTPのみに絞り、v1の範囲を小さく保てる

### Negative
- Versionごとのcanaryとトラフィック分割がない
- 関数の呼び出し認証を利用者が自前で実装する

### Risks
- Functions Framework契約に対応するbuilderが、gVisor下・非root・PSS restrictedで動くかはスパイクで確認する（ADR-0070の`BP_DISABLE_PTY`と同種の回避策が要る可能性）

## Related

- [ADR-0064](0064-faas-as-separate-function-crd-caas-first.md)・[ADR-0108](0108-faas-runtime-knative-configuration-with-self-generated-ingressroute.md)
- [ADR-0063](0063-workload-identity-federation-consolidated-in-iam.md)・[ADR-0080](0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)・[ADR-0083](0083-release-build-retention-gc-and-build-limits.md)
- [function-design.md](../design/function-design.md)
