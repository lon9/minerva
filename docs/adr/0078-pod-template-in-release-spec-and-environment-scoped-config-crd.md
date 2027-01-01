# ADR-0078: Pod templateはRelease.specに置き、Config/SecretsはEnvironmentスコープの不変ConfigRevision CRD＋K8s Secretで持つ

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md)のCRDスキーマには、コンテナポート・command/args・probe・環境変数の置き場がなかった。Applicationはscaling/resources/`activeReleaseRef`、Releaseは`buildRef`/`configRef`/`rolloutStrategy`しか持たない。FlaggerのCanary分析はreadinessに依存するため、probeは必須の入力である。

また`Release.spec.configRef`の指す実体（Config/Secrets Service）は「スコープ外」のまま残っており、環境変数・シークレットを渡せない状態では実アプリが動かせない。Podの定義とConfig/Secretsは互いに依存するので、まとめて決める。

制約は次の通り。

- Releaseのspecは作成後不変で、Rollbackは`activeReleaseRef`の書き戻しだけで表現する（[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)）。Rollbackで「イメージだけ旧世代、起動設定は新世代」という不整合が起きてはならない
- 技術選定は使用リソース最小化を優先する（省リソース方針）。CRDが正で独自Postgresを持たない（[ADR-0003](0003-crd-based-state-management.md)）
- ConfigはEnvironmentごとに値が異なる（staging/production）のが通常である

## Decision

### 1. Pod templateの項目は`Release.spec`に置く

`Release.spec.container`を新設し、次を持たせる。Applicationは可変のscaling/resourcesのみを引き続き持つ。

```yaml
spec:
  container:
    port: int32                     # 必須。HTTPトラフィックを受けるコンテナポート
    command: [string]               # 任意。イメージのENTRYPOINTを上書き
    args: [string]                  # 任意
    env: [{name: string, value: string}]   # 任意。非機密のリテラルのみ
    readinessProbe: {type: http|tcp, path: string, initialDelaySeconds, periodSeconds, failureThreshold}
    livenessProbe:  {同上}          # 任意
  configRef: string                 # 任意。同一Namespace内のConfigRevision名（2.）
```

- `readinessProbe`を省略した場合は`port`へのTCPチェックを既定とする。probeの`type`はhttp/tcpのみ（execはYAGNIで見送り）
- 環境変数は「Release.spec.envのリテラル」と「configRefの内容」の2経路とする。同名キーは`env`が優先する。シークレットは`env`に書けない（クライアント・サーバー双方で拒否し、`configRef`経由のみとする）

### 2. Config/Secretsは不変の`ConfigRevision` CRD＋K8s Secretで持つ（ミドルウェアは導入しない）

`ConfigRevision`（`paas.dev/v1beta1`、Namespace-scoped）を、Releaseと同じ`env-<environment_id>` Namespaceに置く。ConfigはEnvironment単位のリソースであり、Releaseからの参照が同一Namespace内で完結し、Namespaceを跨ぐコピーが要らない。

```yaml
apiVersion: paas.dev/v1beta1
kind: ConfigRevision
metadata:
  name: <config-name>-<revision>    # 例: app-settings-3
  namespace: env-<environment_id>
  labels: {paas.dev/config-name: <config-name>, paas.dev/project-id: <project_id>}
spec:                                # 作成後不変
  configName: string
  revision: int32                    # 単調増加。サーバーが採番
  data: {key: value}                 # 非機密の値
  secretRef: string                  # 任意。値を保持するK8s Secret名（cfg-<config-name>-<revision>、immutable: true）
  secretKeys: [string]               # Secretのキー名のみ。値はCRDに持たない
```

- 「更新」は新しいrevisionの作成であり、既存revisionは書き換えない。Releaseは特定のrevisionを`configRef`で固定するため、Rollbackで設定も一緒に戻る
- Secret値の保存先は`SecretStore`インターフェースの背後に置く。v1の実装はK8s Secret（`immutable: true`）とし、**etcdの保存時暗号化を必須のデプロイ前提**とする。External Secrets Operator・OpenBao/Vaultは導入しない。差し替えが必要になった時点で`SecretStore`の実装を追加する
- シークレット値は書き込み専用とする。`GetConfig`等はキー名のみを返し、値を返すRPCは設けない
- ApplicationReconcilerは`configRef`のrevisionを読み、`data`をenvへ、`secretRef`を`envFrom.secretRef`へ写像する。`configRef`の変更はpod templateの変更なので、通常のロールアウト（Flagger）が走る
- 参照中のrevision（いずれかのReleaseの`configRef`）はGCしない。参照されていないrevisionは、configごとに直近10件を残して削除する

### 3. サービス構成・認可

- `services/config`（`config-admin`）を新設し、ConfigRevisionのCRUDとSecret書き込みを行う。独自Postgresは持たない
- 権限キーは`config.configs.read`/`config.configs.write`/`config.configs.delete`とする。secret値を読む権限は定義しない
- 有効化は`OPT_IN`（[ADR-0076](0076-service-enablement-policy-core-always-on-workload-opt-in.md)）、`depends_on`はApplication（[ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md)）。Application未作成でもConfigを先に作れるよう、`config-admin`は[ADR-0059](0059-environment-crd-for-namespace-bootstrap.md)のEnvironment ensureをApplication Serviceと共通のロジックで行う。Namespaceの削除（`OnProjectDeleted`/`OnEnvironmentDeleted`）は従来通りApplication Serviceが担い、ConfigRevisionとSecretはNamespaceごと消える
- 監査ログ（`pkg/auditlog`）にはキー名と操作のみを記録し、値は記録しない

## Alternatives Considered

### Alternative 1: 起動設定をApplication.specに置く
- **Pros**: 起動設定の変更にReleaseの作成が不要
- **Cons**: Rollbackで旧イメージに新しい起動設定が当たり、壊れうる
- **Why not**: Rollbackの正しさ（Releaseの不変性）を優先する

### Alternative 2: Config/Secretsを独立サービス＋Postgresで持つ
- **Pros**: 履歴・検索・暗号化を自由に設計できる
- **Cons**: 新規DBと運用が増える。省リソース方針に反する
- **Why not**: CRDとK8s Secretで要件を満たせる

### Alternative 3: External Secrets Operator / OpenBao / Vault
- **Pros**: 動的Secret・ローテーション・監査が強い
- **Cons**: Operatorやraftクラスタの運用が増え、IAMの権限モデルとポリシーが二重管理になる
- **Why not**: v1の要件に対して過剰。`SecretStore`の背後に置いたので後から差し替えられる

### Alternative 4: ConfigをProjectスコープにする
- **Pros**: Environment間で値を共有しやすい
- **Cons**: Podと同じNamespaceへのコピーが要り、コピーの整合性と削除経路が増える
- **Why not**: 値はEnvironmentごとに異なるのが通常で、Environmentスコープの方が単純

## Consequences

### Positive
- Rollbackでイメージ・起動設定・Config/Secretsが一貫して戻る
- 追加のミドルウェアも独自DBも不要で、Bucket CRD（[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)）と同じ「CRDが正」の構成に揃う
- Flaggerのreadiness依存の入力が定義された

### Negative
- Secret値がetcd（およびそのバックアップ）に載る。保存時暗号化と、バックアップの暗号化・アクセス制御が前提になる
- クラスタ管理者はK8s経由でSecretを読める
- 環境変数の経路が`env`とconfigRefの2つに分かれる

### Risks
- etcd暗号化が無効なクラスタで動かすとSecretが平文保存される。`config-admin`の起動時、またはHelm chartのpreflightで検出する方法を実装時に決める
- revisionのGCが参照判定を誤ると、Rollback先のconfigが消える。GCは「いずれかのReleaseが参照中」を必ず除外し、テストで固定する
- Environment削除でConfigも消えるため、復旧手段はbackup/restoreに依存する。バックアップ設計（未検討事項9番）で扱う

## 改定（2026-12-08、[ADR-0153](0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)）

インラインのシークレット値を廃止した。Decision 2のうち次を置き換える。

- `ConfigRevision`はシークレット値を受け取らない。`secretRefs: [{name, secret, version}]`で同じProjectのSecret Serviceの版を参照する（`latest`は不可）
- 値はConfigRevisionの作成時に、`config-admin`が呼び出し元のトークンをゲートウェイ経由で転送して読み、K8s Secretに展開する。1つでも読めなければ何も作らない
- CRDの`secretRef`は`secretName`（展開先のK8s Secret名）に改名し、`secretKeys`と`secretsVersion`は削除した
- 展開した値はetcdに載るので、etcdの保存時暗号化の前提は変わらない
