# Kind スタック 設計

ローカルの Kind クラスタ（`minerva-dev`）に、コントロールプレーン全体を本番と同じ Helm chart だけで導入する検証環境の設計。
`kind-stack-*-implementation-todo.md` は「何が済んだか」の記録で、このファイルは「どういう構成で、なぜそうなっているか」を扱う。手順の詳細は [RUNBOOK.md](../guides/RUNBOOK.md) の "The whole stack inside kind"。

## 目的と非目的

- **目的**: 本番の chart・values 構造・NetworkPolicy・admission policy を通した状態で、ログインから API 呼び出し、Build → Release、Function、Database、PubSub などの通しを確認する。chart の穴（権限、ポート、順序、ラベル）をここで見つける。
- **非目的**: 性能・容量の検証、高可用性の検証、外部公開。replica は 1、冗長構成は取らない。
- 別の起動経路として、ホスト実行の goreman（`make dev*`、`make dev FEATURES=application`）がある。**同じクラスタで両方は動かさない**（zot などの同名オブジェクトが衝突する）。Kind スタックは「本番に近い形」、goreman は「素早い開発ループ」の位置付け。

## 全体像

```
host (WSL2)
 ├─ kubectl port-forward  :8000 → svc/traefik            (web: Console, テナントAPI, CLI)
 │                        :8001 → svc/traefik-internal   (Operator entryPoint)
 │                        :4444 → svc/hydra-public       (トークンエンドポイント)
 │                        :8443 → svc/traefik:443        (テナントのアプリ *.apps.localtest.me)
 └─ docker
     └─ kind cluster "minerva-dev" (control-plane + worker)
         ├─ クラスタ基盤 (up.sh)      Cilium / gVisor / admission policy / cert-manager / SeaweedFS
         └─ 制御プレーン (stack.sh)   releases.tsv の順に helm upgrade --install
```

kind には LoadBalancer が無く、`stack.sh up` はホストにポートを開かない。ホストから触るものは、上記に Jaeger UI（:16686）を加えた port-forward（`stack.sh forward`、`make dev-stack-forward`）を通る。

最初の3本は認証・API 用の常用経路。Jaeger UI は開発用だが、トレースを見るたびに手で port-forward するのは手間なので `stack.sh forward` に含める（2026-10-31）。それ以外の開発用 UI は必要な時に個別に port-forward する。

| 対象 | コマンド | URL |
|---|---|---|
| Jaeger UI（トレース。既定では入らない。`DEV_TRACING=1` で導入した時だけ `stack.sh forward` が転送する） | `kubectl -n monitoring port-forward svc/jaeger 16686:16686` | `http://localhost:16686`（Query API は `/api/v3/...`。Jaeger v2 に `/api/services` は無い） |
| テナントのアプリ（`stack.sh forward` が転送する。Web Console が表示するワークロードURLもこのポートを使う） | `kubectl -n traefik port-forward svc/traefik 8443:443` | `curl -k --resolve <host>:8443:127.0.0.1 https://<host>:8443/` |

kubeconfig は専用のもの（`~/.local/state/minerva/dev-cluster/kubeconfig`）を `KUBECONFIG` で明示する。Traefik を再作成すると 8000/8001 の forward も落ちる。

## 2層構成

| 層 | スクリプト | 責務 | 変更頻度 |
|---|---|---|---|
| クラスタ基盤 | `deploy/dev/cluster/up.sh`（`make dev-cluster-up`） | kind 本体、Cilium（kube-proxy 無し）、gVisor（RuntimeClass `gvisor`）、本番と同じ admission policy、cert-manager、SeaweedFS | 低い。バージョンは `versions.env` が唯一の正 |
| 制御プレーン | `deploy/dev/cluster/stack.sh`（`make dev-stack-up`） | 全サービスと依存（Postgres、Valkey、NATS、ClickHouse、Hydra、Traefik、Prometheus ほか）の Helm release | 高い。idempotent |

`up.sh` は「本番と同じ要件を満たすようクラスタ側を作る」方針（[ADR-0089](../adr/0089-dev-cluster-meets-sandbox-requirements-instead-of-code-level-switch.md)）で、コード側に dev 用の切り替えスイッチを入れない。バージョン（Kubernetes、Cilium、gVisor、Traefik chart など）は本番に合わせ、本番との差で出るバグをここで先に見つける。

## stack.sh の設計

### 導入内容はデータ

- `stack-values/releases.tsv` — release、chart、namespace を **導入順**に並べた一覧。順序の正。
- `stack-values/<release>.yaml` — release ごとの Kind 用 values。**Secret の名前だけを持ち、値は持たない**。
- スクリプトは両者を読むだけで、サービスごとの分岐は pre/post フック（下記）に限る。

### 導入順の要点

1. 依存を先に: CloudNativePG → Postgres → Valkey → NATS → ClickHouse。
2. 認証: Hydra → `iam-nodeagent`（**最初**）→ `iam-authz` → `iam-admin`。
3. 各サービスは DB の migrate Job を先に。`organization-admin` は `project-admin` より前（project が organization の platform ポートを直接呼ぶ）。
4. `paas-crds` → `traefik` → Prometheus / Flagger / ログ基盤 → `zot` / `registry-admin` → 実行基盤（config / application / orchestrator / release / build）。
5. 周辺サービス（Database、Metering、PubSub、Function、Routing）。最後に `web-console`、`mcp-adapter`。

順序の不変条件は `stack-values/stack_values_test.go` の `TestInstallOrder` が検査する。

### 秘密情報

- DB パスワード、Hydra の system secret、master key などは `openssl rand` で一度だけ生成し、`~/.local/state/minerva/dev-cluster/stack-secrets/`（mode 0600）に保存する。再実行で再利用する（再生成すると DB の role と合わなくなる）。
- Secret へは argv ではなく**ファイル経由**で渡す（`--from-file`）。リポジトリ・values・プロセス一覧に平文を残さない。
- 平文の秘密が values に無いこと、Secret の参照名と作成側が一致することはテストで担保する。

### フック

`pre_install_<release>` / `post_install_<release>` は、Helm だけでは表せない手当てに限る。

| release | 内容 |
|---|---|
| postgres | 後続の前に role と DB の作成完了を待つ（`--wait` は CR を見ない） |
| workload-rbac, traefik | 手作りリソースが残っていると Helm が adopt を拒否するため、Helm 管理外のものだけ先に削除 |
| nats-tenant | operator mode の認証 Secret を、既に完成していれば作り直さない |
| orchestrator | Knative Serving の CRD を先に入れる |
| routing-controller | ClusterIssuer（Pebble）、CoreDNS の rewrite、dev-dns |

### イメージ

values が `ghcr.io/minerva/` を参照する release だけ、**未ビルドのイメージのみ**を `flock tmp/air-build.lock` 配下でビルドし `kind load` する。`FORCE_BUILD=1` で全て再ビルド。Build Pod が使う上流イメージは digest 固定のものをノードの containerd に pull しておく（`kind load` はマルチアーキの digest が変わるため使わない）。

### 実行時に決まる値（overlay）

Hydra クライアント ID やログインプロバイダのように、スタックが動いてから初めて決まる値は `stack-secrets/overlays/<release>/*.yaml` に書き、`helm upgrade` の最後の `-f` として重ねる。Secret の中身は overlay に入らない。

## ブートストラップの設計（循環依存の解消）

`iam-admin` などは Hydra クライアント（ServiceAccount）を chart の必須値として要求するが、ServiceAccount は Operator がログインしないと作れない。

1. `stack.sh up` が `bootstrap-placeholder` の Secret を「**無い時だけ**」入れて、先に全 Pod を立てる。
2. ユーザーが外部 IdP（既存の `IAM_ADMIN_LOGIN_PROVIDERS` 方式。dev 用 IdP は作らない）で Operator ログインする。
3. `make dev-stack-bootstrap`（`bootstrap.sh`）が信頼済み ServiceAccount を作り、Secret を本物に差し替え、client id を overlay に書き、`stack.sh up` を再実行し、権限カタログを IAM へ取り込む。冪等。

ログインに必要な値は `~/.local/state/minerva/dev-cluster/login.env`（手書き、mode 0600）から読む。無ければログイン無しで入る。ユーザー作業は IdP 側に Kind 用 redirect URL を登録することと、Operator ログイン。

## ネットワークと認証

- **入口**: Traefik（AuthN / TLS のみ。AuthZ は各サービス）。Kind では Service を ClusterIP にし、NetworkPolicy の `internalFrom` / `clientFrom` に許可元（namespace + podLabels）を明示する。
- **Hydra**: issuer は `https://hydra-public...`（トークンの `iss` はこれ）。ブラウザから見える URL は `localhost:4444` で、両者は別物。SPA は `hydraIssuer` を別に持つ。
- **認可**: 各サービスは `iam-nodeagent` の UDS 経由で `iam-authz` を呼び、届かなければ直接呼ぶ。UDS のためにクライアント chart は `authz.socketGID` を `supplementalGroups` に持つ。
- **テナントのアプリ**: `<name>.apps.localtest.me`（127.0.0.1 に解決）。到達は `stack.sh forward`（`svc/traefik 8443:443`）と `curl --resolve`。
- **テナントPodからPlatformへの到達**（`stack.sh` の `wire_tenant_reach`、冪等）: StorageがS3エンドポイントとして返す `s3.localtest.me:8000` は、クラスタ外では127.0.0.1だがPodからは別物になる。CoreDNSの `rewrite` でTraefik（web entryPoint 8000。Environmentのegressが許可済みで、SeaweedFSへルーティングする）に向ける。NATSはクラスタ内Serviceなので `tenant-nats-egress.yaml` でegressを許可する。
- **ACME**: カスタムドメイン検証は Pebble を CA にし、CoreDNS の rewrite で cert-manager と Pebble が名前解決する。

## 本番との差

| 項目 | Kind | 本番 |
|---|---|---|
| replica | 1（Postgres、ClickHouse + Keeper、NATS、SeaweedFS、各サービス） | 冗長構成 |
| LoadBalancer | 無し（port-forward） | 有り |
| Postgres バックアップ | 無し（chart に ObjectStore / ScheduledBackup が未実装） | 必要 |
| NATS の認証・TLS | 無し（Tenant NATS は operator mode） | 必要 |
| ACME CA | Pebble | 公開 CA |
| ドメイン | `localtest.me` | 実ドメイン |
| ClickHouse `insertQuorum` | 1 | 複数レプリカ前提 |

本番相当の Helm の穴（Postgres バックアップ、NATS 認証・TLS、SeaweedFS 冗長）は、Kind 上で検証する意味が薄いため範囲外（[追加ロードマップ](../todo/kind-stack-additions-roadmap.md)）。

## 検証の仕組み

- **chart / values の静的検査**: `deploy/dev/cluster/stack-values/*_test.go`。全 release のレンダリング、平文秘密の不在、Secret 参照と作成の一致、導入順序、issuer 一致。release が増えると自動で対象になる。サービス追加ごとのテスト（`database_test.go`、`pubsub_test.go` など）もここにある。
- **実機の通し**: `e2e/devcluster/`（`make test-dev-cluster`）。多くは `stack.sh forward` と `minerva auth login --profile kind` が前提で、届かなければ skip する。
- **実機でしか分からない穴**は、まず手で再現し、chart 単体テストに落として再発を防ぐ（socket path、`supplementalGroups` など）。

## 既知の罠

起動前の点検は skill `kind-stack-preflight` に従う。

- **port-forward は勝手に死ぬ**。Docker / WSL2 の再起動、長時間の放置、Traefik / Hydra の再起動（`stack.sh up`、`dev-stack-bootstrap` の後）で落ちる。`not authenticated` や `connection refused` はまず forward を疑う。`stack.sh forward` は 3 本まとめて止まる（`trap 'kill 0'`）。止まった forward は PID 指定で止め、`pkill -f` は使わない（自分のシェルも殺す）。
- **ビルドは `flock tmp/air-build.lock` で直列化**する。入れ子にしない（`stack.sh` 内部が同じロックを取るため自己デッドロック）。`./...` は使わない。
- **イメージは未ビルドの時だけビルドされる**。ソースを変えたのに古いコードで動くなら `FORCE_BUILD=1 make dev-stack-up` を行い、`dev-stack-bootstrap` を再実行する（付与可能ロールはカタログ取り込み時に登録される）。
- **`invalid_client` / `bootstrap-placeholder`** は chart の不具合ではなく、`bootstrap.sh` が未実行という意味。
- **古いCRDバージョン**: chartが落とした版（v1alpha1→v1beta1）が `status.storedVersions` に残るCRDは `helm upgrade` が失敗し、改名を取り逃したクラスタではEnvironmentが `AwaitingProvisioning` のまま進まない。`stack.sh` の `recreate_stale_paas_crds` が、オブジェクトが無いときだけCRDを消してHelmに作り直させる（リリース前なのでストレージ移行はしない）。オブジェクトが残っていれば止まるので、消すかクラスタを作り直す。
- **`--wait` を付けない release がある**（Traefik は LoadBalancer が無く 3 分でタイムアウトする）。
- **Helm 管理外の旧リソース**があると `invalid ownership metadata` で失敗する。フックが消す対象にない場合は手で削除する。
- **Docker のリセット**でクラスタが消えることがある。`dev-cluster-up` から作り直し、`dev-stack-up` と `dev-stack-bootstrap` をやり直す。
- メモリは 9GB 以上が目安。逼迫したら Flagger / zot、Function（Knative）、可観測性の順に外すことを検討する。

## 関連

- ADR: [0089 dev クラスタが sandbox 要件を満たす](../adr/0089-dev-cluster-meets-sandbox-requirements-instead-of-code-level-switch.md)
- 進捗: [コア + 認証](../todo/kind-stack-implementation-todo.md) / [実行基盤](../todo/kind-stack-exec-platform-implementation-todo.md) / [Database](../todo/kind-stack-database-implementation-todo.md) / [Metering](../todo/kind-stack-metering-implementation-todo.md) / [PubSub](../todo/kind-stack-pubsub-implementation-todo.md) / [Routing](../todo/kind-stack-routing-implementation-todo.md) / [Function](../todo/kind-stack-function-implementation-todo.md) / [可観測性](../todo/kind-stack-observability-implementation-todo.md) / [AI](../todo/ai-service-implementation-todo.md)（Phase 8のKindスタック導入） / [追加ロードマップ](../todo/kind-stack-additions-roadmap.md)
- 手順: [RUNBOOK.md](../guides/RUNBOOK.md)
