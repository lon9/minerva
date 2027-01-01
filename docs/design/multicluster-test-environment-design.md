# マルチクラスタ検証環境（パブリッククラウド）設計

> **この文書は Hetzner 版の記録で、2026-11-24 に事業者を OCI に、2026-12-09 に Vultr に変えた。** 現在の実装は [deploy/infra/vultr/](../../deploy/infra/vultr/README.md)、計画は [multicluster-cloud-test-plan.md](./multicluster-cloud-test-plan.md)、TLS とクラスタ間の信頼は [ADR-0145](../adr/0145-oci-test-environment-tls-termination-and-cross-cluster-trust.md)。以下の `deploy/infra/hetzner/` は git の履歴（`216d905a`）にだけある。下の「決まっていないこと」の 3 件は ADR-0145 で決めた。

Platformクラスタ1つ・ワークロードクラスタ2つの3クラスタを、パブリッククラウド上に最安で立てて通しを確認する検証環境の設計と作業記録。コードは `deploy/infra/hetzner/`（履歴のみ）。クラスタ間の通信方向は [cluster-topology-design.md](../architecture/cluster-topology-design.md)、決定の経緯は [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)、Kind 版は [kind-stack-design.md](./kind-stack-design.md) を正とする。進捗は [multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md) に記録する。

**状態（2026-11-21）**: コードは書いたが、一度も `apply` していない。検証したのはオフラインの検査（`tofu validate` / `tofu test` / Go のテスト）だけで、実クラスタでは動かしていない。

## 目的と非目的

- **目的**: Kind では確かめられない、実IP・DNS・TLS・mTLS・ファイアウォールをまたぐクラスタ間通信と、本番の Helm 経路（`deploy/helmfile`）を通す。1クラスタ = 1VM で、Kind と同じ「同一ホスト内」ではなく別ホスト・別IPにする。
- **非目的**: 性能・容量・高可用性の検証（単一ノード、replica 1）、常時稼働。検証の間だけ立てて `tofu destroy` で消す。

## 方針

| 論点 | 決定 | 理由 |
|---|---|---|
| 事業者 | Hetzner Cloud | 最安。時間課金、固定IP付き、LB不要。ハイパースケーラは同条件でも約2倍以上になる。 |
| クラスタの形 | 1クラスタ = 1VM のシングルノード k3s | マネージドK8s（EKS/GKE/AKS）はクラスタ数分のコントロールプレーン料金がかかる。3クラスタを1VMに同居させると Kind と同じで、実ネットワークを通せない。 |
| CNI・ランタイム | Cilium（kube-proxy置換）、gVisor（RuntimeClass `gvisor`） | dev と同じ構成にそろえる（ADR-0089）。バージョンは [versions.env](../../deploy/dev/cluster/versions.env) と同じで、ずれたらテストが落ちる。 |
| 公開経路 | LBなし。Traefik がVMのホストポートを直接使う | LB は1台あたり月 €5 前後かかる。 |
| ストレージ | local-path とクラスタ内 SeaweedFS | 外部のオブジェクトストレージ・ブロックストレージを使わない。 |
| サーバー種別 | x86（`cpx32` 既定）。ARM（`cax*`）は拒否 | サービスのイメージは amd64 のみ。アイドル時の Platform が約5.8GB（[footprint.md](../architecture/footprint.md)）なので 8GB。 |
| IaC | OpenTofu（バージョンは `deploy/infra/vultr/mise.toml` で固定） | OSS 化の意向に合う。Terraform でも動く。 |
| 認証情報 | 環境変数のみ（`HCLOUD_TOKEN`、`CLOUDFLARE_API_TOKEN`） | ファイル・リポジトリに置かない。Cloudflare のトークンは対象ゾーンの DNS 編集だけ。 |
| 運用 | 検証期間だけ立てて消す | 費用は「稼働時間 × 3台」で決まる。数日で数ユーロの見込み（価格は契約前に要確認）。 |

## 構成

```
                    Cloudflare DNS（プロキシなし）
   *.platform名 ──▶ Platform VM        *.w1.apps.<domain> ──▶ w1 VM
   api-platform                         api-w1                  *.w2.apps.<domain> ──▶ w2 VM
                                                                api-w2
```

- 公開名は `platform_domain` の下に置く。Platform: `console` `api` `hydra` `registry` `iam-authz` `otlp` `s3` `nats` `workload`。各クラスタの apiserver 名: `api-<id>`。テナントのアプリ: `<slug>-<hash>.<id>.apps.<domain>`（ADR-0080）。
- apiserver へは IP ではなく名前でつなぐ（`tls-san` に入れる）。
- DNS はプロキシしない（mTLS と TLS パススルーは Cloudflare のプロキシを通せない）。

### ファイアウォール

| 宛先 | ポート | 許可元 |
|---|---|---|
| 全ノード | 22 | `admin_cidrs` のみ |
| Platform | 6443 | `admin_cidrs`、ワークロード2台（issuer の discovery / JWKS 取得） |
| Platform | 8002（Traefik workload entryPoint、mTLS）、4222（テナントNATS） | ワークロード2台のみ |
| Platform | 80 / 443 | 全体 |
| ワークロード | 6443 | Platform と `admin_cidrs` のみ |
| ワークロード | 80 / 443 | 全体（テナントのアプリ、ACME） |

`admin_cidrs` に既定値はなく、`0.0.0.0/0` を拒否する。各ファイアウォールが相手の IP を参照するので、IP は `hcloud_primary_ip` を先に作り、サーバー経由の参照による循環を避けている。`auto_delete = false` で、サーバーを作り直してもアドレスと DNS を保つ。

## 構成要素と責務

| 層 | 場所 | 内容 |
|---|---|---|
| インフラ | `deploy/infra/hetzner/main.tf` | VM、固定IP、ファイアウォール、SSH鍵、DNS |
| ノード初期化 | `cloud-init.yaml.tftpl` | k3s（flannel・kube-proxy・Traefik・servicelb を無効化。metrics-server はApplicationのHPAが使う）、Cilium（k3s の HelmChart）、gVisor（sha512 検証付き）、RuntimeClass `gvisor`、匿名の issuer discovery |
| Helm | `deploy/helmfile/*.gotmpl` | リリースの順序は dev の `releases*.tsv` から生成（ADR-0143）。values は共有（`$MINERVA_VALUES_DIR`）とクラスタ別（`$MINERVA_CLUSTER_VALUES_DIR`）の2層 |
| クラスタ間の配線 | `deploy/infra/hetzner/wire/` | `wire.sh`（実クラスタに触れる）と `lib.sh`（描画のみ。Go でテスト） |

ワークロードの `service-account-issuer` は `https://kubernetes.default.svc.<id>` で、Platform は既定のまま。クラスタごとに issuer を変え、`(issuer, subject)` の Binding が衝突しないようにする（ADR-0097、dev の `up.sh` と同じ規則）。

### 配線（`wire.sh`）

dev の `oidc-trust.sh` / `kube-clusters.sh` と、cert-manager README の手順の本番版。Platform の CA はノードが起動してからでないと分からないので、cloud-init ではなく起動後に行う。

1. `kubeconfigs`: SSH で kubeconfig を取得し、サーバー名を `api-<id>.<domain>` に直す。
2. `trust`: ワークロードの apiserver に AuthenticationConfiguration（Platform の issuer、discoveryURL、CA、そのクラスタだけの audience `minerva-workload-api-<id>`、ユーザー名は `platform:` + `sub`）を入れる。Platform の Pod は、クラスタごとの自身の projected token で接続する（長寿命の秘密を持たない。[ADR-0147](../adr/0147-create-and-join-workload-clusters-from-the-operator-side-cli.md)の5）。
3. `values`: ワークロードごとの上書き values（7 リリース）、`project-admin` の `clusters`、各サービスの `kubeClusters` を描画する。純粋な Platform に「default」ワークロードは無いので、seed の `default` は `DRAINING` にして、新規 Project が w1 / w2 にだけ置かれるようにする。
4. `secrets`: Platform の各サービスの namespace に `kube-clusters` Secret を作る。
5. `mtls`（Platform の cert-manager が入った後）: クラスタごとのクライアント証明書を発行し、ワークロードの `iam-nodeagent-backend-tls` / `otlp-client-tls` に配る。

## 手順（概要）

```sh
tofu apply
wire/wire.sh pre-helm
eval "$(wire/wire.sh env platform)"; helmfile -f deploy/helmfile/helmfile.yaml.gotmpl sync
wire/wire.sh mtls
eval "$(wire/wire.sh env w1)"; helmfile -f deploy/helmfile/workload-cluster.yaml.gotmpl sync   # w2 も同様
tofu destroy    # 検証が終わったら
```

状態（kubeconfig、描画した values、鍵）は `~/.local/state/minerva/hetzner-mc` に 0600 で置き、git には入れない。

## 決まっていないこと

1. **Platform の web entryPoint の TLS 終端。** `deploy/helm/traefik` は `webTLS.terminatedUpstream: true`（前段のLBがTLSを終端する）でないと描画を拒否する。LBなしの本構成では終端する主体がない。
   - 案A: Hetzner Load Balancer を足す（月 €5 前後。リソースと証明書の管理が増える）。
   - 案B: ノード上の Caddy/nginx が Let's Encrypt（DNS-01）で終端し、8000 へ転送する（追加費用なし）。**推奨はB**。
   - `apply` の前に決める。
2. **ワークロード側コントローラーから Platform RPC への私設CA の信頼。** `lib.sh` は `workload.<domain>:8002` へ向けるが（dev の NodePort 構成に名前を合わせた）、私設 CA を values で指定できるのは iam-nodeagent と Traefik の OTLP だけ。orchestrator や build-controller が信頼する方法（または別経路）が未決定。生成した上書き values は出発点であり、検証済みではない。
3. **ワークロードの JWKS。** `project-admin` の `jwks_url` は各 apiserver を直接指す。iam-admin の HTTP クライアントが k3s の CA を信頼するか未確認（dev は平文 HTTP のプロキシで避けている）。

## 実機で初めて確認する箇所

- k3s の containerd への gVisor 登録（`config-v3.toml.tmpl` とプラグインパス）。k3s のドキュメントから書いたもので未起動確認。gVisor 指定の Pod が起動しなければ最初に疑う。
- `k3s_version`（`v1.37.0+k3s1`）、Hetzner のサーバー種別・ロケーションの在庫、アドレス未割当の `hcloud_primary_ip`。
- `wire.sh` の全手順。特に config.yaml への追記と k3s の再起動、`mtls`。
- クライアント証明書の更新は手動（ワークロード側のコピーは自動更新されない）。

## 作業記録（2026-11-21）

1. 方式の検討（最安構成、必要な準備）。
2. OpenTofu でインフラ定義と cloud-init を作成。`tofu test` 7件（ファイアウォールの許可範囲、全開放・ARM の拒否、issuer の付け方、dev とのバージョン一致、`wire.sh` が前提にする config.yaml の末尾構造）。
3. helmfile の生成器を、values の2層化に合わせて変更。生成物を `*.gotmpl` にし、旧 `helmfile.yaml` / `workload-cluster.yaml` を置き換えた（互換のために残していない）。helmfile 1.8.4 の実機で上書きが効くことを確認。
4. `wire.sh` / `lib.sh` と、描画関数の Go テスト（`project-admin` の実際のパーサ、チャートの values のキーとの照合）。キーをわざと壊して、テストが失敗することを確認した。
5. 上記の「決まっていないこと」を発見して記録。

## 次にやること

1. TLS 終端の方式を決める（案B を推奨）。
2. 共通の土台 values（イメージ、`traefikNamespace` など約50リリース分）を用意する。
3. トークンを環境変数に入れて `tofu plan`。確認後に `apply` と `wire.sh`、Helm の順に通す。
4. 実機で出た修正をここと README に反映する。
