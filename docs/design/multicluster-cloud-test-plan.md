# クラウド検証環境 計画書（OCI → Vultr）

> **2026-12-09 に事業者を Vultr に変えた。** 以下の §1 以降は OCI 版の計画（3 クラスタ・同居構成）の記録で、現在の計画は下の「Vultr への切り替え」と [Vultr 版 TODO](../todo/vultr-multicluster-test-env-implementation-todo.md) を正とする。

## Vultr への切り替え（2026-12-09）

- **経緯**: OCI のアカウントが停止され、異議申し立ても拒否された（2026-12-09）。Hetzner も Account disabled、GCP は無料枠が無い。2026-11-24 に Vultr を見送った理由（OCI と同程度の料金で Arm が無い）のうち、料金は OCI の無料枠が使えなくなったので差にならない。
- **選定理由**: 時間課金で、使い捨ての VM・VPC・ファイアウォール・予約 IP を OpenTofu（`vultr/vultr`）で作って消せる。東京（`nrt`）があり、最小構成の Regular Performance（`vc2`）は 1 時間 $0.027（2 vCPU / 4GB）〜 $0.11（6 vCPU / 16GB）（2026-12-10 に `GET /v2/plans` で確認）。停止したインスタンスも課金されるので、使い終えた VM は破棄する。
- **arm64 は検証できない**: Vultr に arm64 のプランは無い。[ADR-0144](../adr/0144-one-architecture-per-cluster-with-multiarch-platform-images.md) の amd64 と arm64 の混在構成は、別の事業者が使えるようになるまで未検証のまま残す（OCI の Phase 4・5 で arm64 の 1 台と混在の 3 台は確認済み）。
- **構成**: Storage（[ADR-0149](../adr/0149-dedicated-storage-cluster-traefik-server-tls-volumesnapshot-federation.md)）とテナント NATS（[ADR-0150](../adr/0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md)）を別クラスタに分けた 5 クラスタ（Platform / Storage / NATS / w1 / w2）に、`clusters create` 用の素の VM を加える。w2 と素の VM は使う区間だけ立てる。
- **実装**: [deploy/infra/vultr/](../../deploy/infra/vultr/README.md)。`wire/`・`values/`・テストは OCI 版から移した（cloud 非依存）。`tofu output` の形は変えず、`nodes[*].role` に `storage` と `nats` が加わる。


本番系の TODO と動作確認のために、Platform 1 + ワークロード 2 の計 3 クラスタをクラウド上に立てる計画。事業者は **OCI（Oracle Cloud Infrastructure）一本**とする（2026-11-24 決定）。Hetzner は本人確認に 25 ドルのチャージが必要、Vultr は OCI と同程度の料金で Arm の選択肢が無いため見送った。

- 設計の経緯と配線（`wire.sh`）の手順: [multicluster-test-environment-design.md](../design/multicluster-test-environment-design.md)。事業者以外の方針（1 クラスタ = 1 VM の k3s、LB なし、Cilium + gVisor）はそのまま引き継ぐ。
- トポロジ: [cluster-topology-design.md](../architecture/cluster-topology-design.md)
- Helm の分類: [multi-cluster-helm-implementation-todo.md](../todo/multi-cluster-helm-implementation-todo.md)
- arm64 対応の現状: [arm64-readiness-inventory.md](../spikes/arm64-readiness-inventory.md)。作業（arm64 対応と本環境を 1 つの流れにしたもの）: [multicluster-cloud-test-env-implementation-todo.md](../todo/multicluster-cloud-test-env-implementation-todo.md)

作成日 2026-11-23、OCI 版に改訂 2026-11-24。実装は deploy/infra/oci/（2026-11-25。2026-12-10 に `deploy/infra/vultr/` へ移して書き直した）。移植元は git の履歴の deploy/infra/hetzner/（削除済み）（`216d905a`）。使い方と確認済みの範囲は同ディレクトリの README を正とする。

## 1. 目的と範囲

- 目的: フルスペック（Function・Database・Pub/Sub・Build を含む）の構成を、実ネットワーク・実 DNS・実 TLS で通して確認する。
- 範囲: 3 台の VM、固定 IP、ネットワークとファイアウォール、DNS、k3s、クラスタ前提部品、Helm リリース、クラスタ間の配線。
- 範囲外: 本番運用（HA、バックアップ運用、監視の宛先）、マネージド Kubernetes（OKE）。
- 使い方: 立てて、確認して、`tofu destroy`。常時稼働はさせない。

## 2. 構成

```
                      Cloudflare DNS（プロキシなし）
                               │
        ┌──────────────────────┼───────────────────────┐
        ▼                      ▼                       ▼
  platform                  w1                      w2
  単一ノード k3s          単一ノード k3s          単一ノード k3s
  コントロールプレーン   テナントの実行基盤      テナントの実行基盤
        ▲   ▲                  │                       │
        │   └── 6443/8002/4222 ┴───────────────────────┘（workload → Platform）
        └────── 6443（Platform → workload の apiserver / JWKS）
```

3 台は同じ VCN（仮想ネットワーク）の公開サブネットに置き、通信は固定のパブリック IP を通す（DNS と k3s の `tls-san` を、VM の作り直しに依存させないため）。

| 項目 | 値 | 根拠 |
|---|---|---|
| プロバイダー | OCI、リージョンはアカウントのホームリージョン（東京 `ap-tokyo-1` なら東京）。3 台とも同一 | **ホームリージョンは後から変えられない。要確認** |
| 段階 A（まず通す） | AMD `VM.Standard.E4.Flex`、3 OCPU（6 vCPU）/ 16GB、ブートボリューム約 100GB | 今のイメージは amd64 のみ。arm64 対応を待たずに通せる |
| 段階 B（arm64 対応後） | **w2 だけ** Arm `VM.Standard.A1.Flex`（OCPU は 3〜6、16GB）にする。Platform と w1 は amd64 のまま（混在） | A1 の 1 OCPU は 1 コア。6 vCPU 相当を 3 で足りるか 6 要るかは実測で決める。シェイプと `arch` はクラスタごとの変数にする。1 クラスタ = 1 アーキテクチャの方針（A 案）はクラスタごとに別のアーキテクチャを許すので、amd64 と arm64 の両方を、Arm 1 台で検証できる |
| 費用（記憶と二次情報、**要確認**） | 段階 A は 1 台約 $70〜95/月、3 台で約 $216〜284/月。段階 B（w2 だけ A1）は、A1 が約 $0.01/OCPU 時 + 約 $0.0015/GB 時で w2 が約 $39（3 OCPU）〜$61（6 OCPU）、E4 の 2 台と合わせて約 $180〜250/月。ディスクは別料金 | 公式の価格表で再確認する。時間課金なので VM を destroy すれば止まる |
| OS | Ubuntu 24.04（Canonical のプラットフォームイメージ。x86_64 と aarch64 の両方がある） | |
| 固定 IP | 1 台 1 つの Reserved Public IP | VM を作り直しても DNS が有効なまま。課金の有無は要確認 |
| DNS | Cloudflare（既存のゾーン）。A レコード、プロキシ無効 | mTLS と TLS パススルーが Cloudflare を通れない |
| IaC | OpenTofu（`oracle/oci` + Cloudflare プロバイダー）。状態はローカル | Hetzner 版と同じ運用 |
| 契約 | 有償（Pay As You Go）にアップグレードして使う | Always Free の枠は 3 台構成に足りない。無料アカウントのままだと A1 の在庫と回収のリスクがある |

サイズの考え方:
- Platform は idle で約 5.8GB（[footprint.md](../architecture/footprint.md)、Kind の開発スタックでの計測）。起動時の山と ClickHouse の実負荷を見込み 16GB。
- ワークロードは k3s、Cilium、Knative、Flagger、Prometheus、log-collector に、gVisor のテナント Pod とビルド（BuildKit）が載る。フルスペックでは 8GB 級だと足りない見込み。実測して余るなら下げる。シェイプ・OCPU・メモリは変数にする。

## 3. 名前（DNS）

`<platform_domain>` はゾーン内の検証用サブドメイン（例 `minerva-test.<zone>`）。

| 名前 | 向き先 |
|---|---|
| `console` `api` `hydra` `registry` `iam-authz` `otlp` `s3` `nats` `workload`.`<platform_domain>` | Platform |
| `api-platform` `api-w1` `api-w2`.`<platform_domain>` | 各クラスタの kube-apiserver（k3s の tls-san） |
| `*.w1.apps.<platform_domain>` `*.w2.apps.<platform_domain>` | 各ワークロードのテナントアプリ（ADR-0080） |

## 4. ネットワーク（VCN とファイアウォール）

OCI は VCN の Security List または Network Security Group（NSG）で通信を絞る。送信元が複数あるルールは 1 本にまとめられるので、NSG を使い、ロールごと（`platform`、`workload`）にルールを分ける。

| 向き | ポート | 送信元 | 用途 |
|---|---|---|---|
| Platform 受信 | 22、6443 | 管理者の IP のみ | SSH、kubectl |
| Platform 受信 | 80、443 | 全体 | Console、トークン、ACME |
| Platform 受信 | 6443 | ワークロードの 2 台 | OIDC discovery と JWKS の取得 |
| Platform 受信 | 8002 | ワークロードの 2 台 | Traefik の workload entryPoint（mTLS） |
| Platform 受信 | 4222 | ワークロードの 2 台 | テナント NATS（SNI で TLS パススルー） |
| workload 受信 | 22、6443 | 管理者の IP のみ | SSH、kubectl |
| workload 受信 | 6443 | Platform | project-admin の JWKS、kubeClusters の API |
| workload 受信 | 80、443 | 全体 | テナントアプリ、ACME |

- 管理者 IP の変数は必須で、IPv4 の /24 より広い指定を拒否する。
- VCN の既定のセキュリティリストは SSH を全体に開ける。セキュリティリストと NSG は許可の和になるので、IaC で管理して TCP を閉じる。
- ピアのルールは、相手の公開 IP とプライベート IP の両方を許可する（どちらが送信元に見えるかは未確認）。
- **OCI の Ubuntu イメージは、ホスト側の `iptables` に 22 番以外を拒否するルールが最初から入っている（記憶ベース、未確認）。** NSG を開けても通らない。cloud-init で OS 側のルールを無効化（または全開）し、ファイアウォールは VCN 側に一本化する。`ufw` の初期状態も合わせて確認する。

## 5. どこに何を入れるか

### 5.1 ノードの OS 層（cloud-init、3 台共通）

| 入れるもの | 備考 |
|---|---|
| sysctl（`ip_forward`、inotify 上限） | |
| OS 側の iptables ルールの無効化 | §4 を参照 |
| gVisor（`runsc`、`containerd-shim-runsc-v1`） | sha512 検証。`RuntimeClass gvisor`（ADR-0081）。配布パスは `$(uname -m)` で決めるので x86_64 / aarch64 のどちらでも同じ手順 |
| k3s 単一ノード | Traefik / servicelb / flannel / kube-proxy を無効化 |
| Cilium（k3s の HelmChart 経由） | kube-proxy 置換あり。`socketLB.hostNamespaceOnly: true` が必須。単一ノードなので WireGuard は無し |
| 匿名で読める OIDC discovery の ClusterRoleBinding と `anonymous-auth=true` | Platform と workload が互いの JWKS を読むため（ADR-0097）。**k3s は既定で `--anonymous-auth=false`** なので、Binding だけでは 401 になる（2026-11-25 に k3s v1.37.0 で確認） |
| Caddy（Platform のみ） | web entryPoint の TLS 終端。HTTP-01（§7-1、ADR-0145） |

差分は 1 つだけ。**workload のみ** apiserver の `service-account-issuer=https://kubernetes.default.svc.<id>` を、クラスタごとに別の値にする。

> gVisor の containerd 設定ファイル（`config-v3.toml.tmpl`、プラグインのパス）は、k3s のドキュメントから書いたもので**未検証**。最初の起動で、`runtimeClassName: gvisor` の Pod が起動するかを最初に見る。

### 5.2 クラスタ前提部品（`deploy/cluster/`、Helm の前に 1 回）

| 部品 | Platform | workload | 備考 |
|---|---|---|---|
| admission（ValidatingAdmissionPolicy） | ○ | ○ | `workload-rbac` リリースに含まれる |
| cert-manager（chart + `deploy/cluster/cert-manager/*`） | ○ | ○ | Platform は mTLS の CA。workload はテナントのワイルドカード（DNS-01 が必須なので、各クラスタに Cloudflare のトークンの Secret が要る）とカスタムドメイン。クライアント証明書は Platform で発行し `wire.sh mtls` が配る |
| Knative Serving（serving-core のみ） | **×** | ○ | `deploy/cluster/knative/apply.sh`。Function 用。ネットワーク層は入れない（Traefik の IngressRoute を FunctionReconciler が作る） |

Platform では `PLATFORM_KNATIVE_ENABLED` を false のままにする（Knative が無いクラスタでは `FunctionUnavailableReconciler` が動くだけ）。

### 5.3 Helm リリース（`deploy/helmfile/`）

**Platform**（`platform-cluster.yaml.gotmpl`、`releases-platform.tsv`）: 約 45 リリース。

| 系統 | リリース |
|---|---|
| データ | cloudnative-pg、plugin-barman-cloud、postgres、valkey、nats、clickhouse |
| 観測 | jaeger、otel-collector、kube-state-metrics、prometheus、alertmanager-bridge、victorialogs、log-collector |
| IAM / 認証 | hydra、iam-nodeagent、iam-authz、iam-admin |
| 各サービス | notification-admin/worker、organization-admin、project-admin、audit-admin/writer、storage-admin/controller、registry-admin、config-admin、application-admin、application-webhook、release-admin、build-admin、workloadobs-admin、database-admin、metering-admin、ai-admin、pubsub-admin、function、routing-admin、mcp-adapter |
| 基盤 | workload-rbac、paas-crds、traefik、zot、nats-tenant、web-console |
| 入れない（workload 専用） | flagger、orchestrator、build-controller、routing-controller、workload-auth、database-backup-credentials |

**workload**（`workload-cluster.yaml.gotmpl`）: 16 リリース。

cloudnative-pg、plugin-barman-cloud、iam-nodeagent、workload-rbac、paas-crds、traefik（apps / workload entryPoint）、kube-state-metrics、prometheus、flagger、victorialogs、log-collector、workload-auth、orchestrator、build-controller、database-backup-credentials、routing-controller

- 順序は helmfile の `needs` に従う。`paas-crds` → `workload-rbac` → `traefik` → `flagger` → controller。
- 値は共通（`MINERVA_VALUES_DIR`）とクラスタ別（`MINERVA_CLUSTER_VALUES_DIR`）の 2 層。どちらも git 管理外。
- バージョンは `deploy/dev/cluster/versions.env` に揃える（k3s は Kubernetes のマイナーを一致させる）。

## 6. 作業の順序

| 手順 | 内容 | 検証 |
|---|---|---|
| 0 | `deploy/infra/vultr/` を作成（履歴の hetzner 版から移植）。`tofu validate` / `tofu test` まで | 認証情報なしで通る |
| 1 | OCI の認証（API キー）を環境変数で渡し、`tofu apply`（段階 A、課金開始） | 3 台が起動し、DNS が引ける |
| 2 | cloud-init の完了確認 | k3s が Ready、Cilium が Ready、gVisor の Pod が動く |
| 3 | `wire.sh pre-helm`: kubeconfig、workload の apiserver の信頼、クラスタ別 values、kube-clusters の Secret | |
| 4 | Platform: 前提部品（admission、cert-manager）、次に helmfile | Traefik まで上がり、Console に届く |
| 5 | `wire.sh mtls`: クライアント証明書を workload へコピー | |
| 6 | workload 2 台: 前提部品（admission、Knative）、次に workload helmfile | controller が Ready |
| 7 | 動作確認（§8） | |
| 8 | `tofu destroy`、Reserved IP も含めて削除 | 請求が止まる |
| 9 | arm64 対応が済んでいれば、手順 1 から**最初から混在**（Platform = E4、w1 = E4、w2 = A1）で立てる。済んでいない場合のみ、全台 E4 で通してから w2 を A1 に作り直し、手順 3・6・7 を w2 についてやり直す | amd64（w1）と arm64（w2）の混在で通る。Placement が Project のアーキテクチャに合うクラスタを選ぶ |

費用を抑えるため、[統合 TODO](../todo/multicluster-cloud-test-env-implementation-todo.md) では、課金されない作業（arm64 対応、イメージ、IaC の骨組み、ローカル検証）を先に終え、無料枠の Arm 1 台で事前確認してから、課金される 3 台を 1 回の窓で立てる。w2 の A1 は、短い窓なら無料枠（月 1,500 OCPU 時間と 9,000 GB 時間。2026-11-25 に公式ドキュメントで確認）に収まる見込み。

## 7. 未決事項（着手前に決める）

1. **Platform の web entryPoint の TLS 終端**。ロードバランサは置かず、ノード上の Caddy で終端する。**証明書は HTTP-01（2026-11-25 決定、ADR-0145）**。2026-11-23 の決定の DNS-01 から変えた（Cloudflare モジュール入りの Caddy と、Caddy に渡すトークンが不要になる）。ただし、テナント NATS の証明書は DNS-01 で取るので、Platform もトークンの Secret を持つ（2026-11-26 決定、ADR-0145）。
2. **初回起動のイメージの取得元**。zot は Platform 内にあり、最初は存在しないので、`ghcr.io` に置く。名前空間と公開範囲は Phase 5 の直前に決める。
3. **Platform の Flagger と workload 専用リリース** → **Platform 専用の一覧 `releases-platform.tsv`**（2026-11-25 決定・実装）。除くのは workload 専用の controller 6 件だけ。paas-crds と workload-rbac は残す（storage-controller が Platform の `Bucket` を reconcile し、その RBAC が workload-rbac にある）。
4. **共通 values の用意** → 2026-11-26 決定・実装。雛形（`deploy/infra/vultr/values/`）と生成器（`wire.sh`）をリポジトリに置き、描画結果と秘密はリポジトリ外の状態ディレクトリに出す。手順は [`deploy/infra/vultr/README.md`](../../deploy/infra/vultr/README.md)。
5. **Go クライアントの workload entryPoint への信頼** → 2026-11-25 決定・実装（ADR-0145）。CA の信頼より手前に、gRPC クライアントがすべて平文で TLS の 8002 に接続できない問題があった。`<SERVICE>_PLATFORM_CA_FILE` で TLS と私設 CA を使う。
6. **iam-admin から workload の JWKS（k3s の CA）への信頼** → `IAM_ADMIN_CLUSTER_CA_FILE`（2026-11-25 決定・実装、ADR-0145）。
7. **クライアント証明書の更新**。workload 側のコピーは自動更新されない。検証期間内（1 年未満）なら不要。
8. **OCI のアカウント周り**: ホームリージョン、Pay As You Go への切り替え、コンパートメントの切り方（検証用に専用を作る）、API キーの発行と保管。

## 8. 動作確認の項目（案）

- クラスタ間: workload → Platform の mTLS、Platform → workload の API（OIDC で信頼）、Workload Identity の交換。
- 実行基盤: Application のビルド → リリース → テナントの URL が `*.w1.apps.<domain>` で開く。gVisor で動く。
- Function: Knative の Revision が立ち、IngressRoute 経由で呼べる。
- 配置: 新しい Project が fill-first で w1 → w2 へ割り当たる。
- Database / Pub/Sub / Storage: Platform の利用側からワークロードへの到達性。
- 観測: メトリクスとログが各クラスタから Platform へ届く。片方の workload を止めても集約系が `PartialFailures` を返す。
- 負荷: Platform の実メモリ使用量を記録し、サイズを見直す。

## 9. リスクと未検証

- Hetzner 版の cloud-init と `wire/` は一度も実行されていない。最初の起動で何か壊れる前提で進める。
- OCI の料金・シェイプ名・東京での在庫は、実際に作るまで確定しない。特に A1（Arm）は在庫切れが起きやすい。amd64 の段階 A では起きにくい。
- OS 側の `iptables` の初期状態は記憶ベースで未確認（§4）。
- Reserved Public IP の課金の扱い（VM に紐づけていない間も課金されるか）は未確認。destroy 時に IP も消す。
- 費用は時間課金。destroy を忘れると段階 A で約 $7〜9/日が続く。
- アカウントの停止・審査のリスクがある。Always Free のまま使うと、回収や停止の対象になりうる。有償に切り替えて使う。
- API キーと秘密鍵は環境変数・リポジトリ外のファイルでのみ扱い、リポジトリには置かない。

## 10. 次の作業

[統合 TODO](../todo/multicluster-cloud-test-env-implementation-todo.md) を正とする。§6 の手順は [README](../../deploy/infra/vultr/README.md#order-of-a-full-run) の順序に置き換わった。

## 11. 結果（2026-11-28）

3 台（Platform = E4、w1 = E4、w2 = A1、各 3 OCPU / 16GB）を 1 回の窓（約 3 時間 35 分）で立て、確認して、削除した。

- §8 の項目: クラスタ間の通信、両アーキテクチャのビルドから URL まで、Function、Database / Pub/Sub / Storage、配置（arm64 の Buildpacks のビルドの Console の画面は利用者が確認した）、観測（w1）、実メモリ（ワークロードありで Platform 約 5.0GB、w1 約 3.3GB、w2 約 3.0GB）を確認した。観測の「片方の workload を止めても `PartialFailures` を返す」は確認していない
- §9 のうち分かったこと: A1 の在庫切れは起きなかった。amd64 の cloud-init と gVisor も動いた。実費はまだ確認していない
- 想定と違ったこと: NSG のルール削除では確立済みの接続が切れない（[ADR-0142](../adr/0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md)）。見つかった問題は統合 TODO の「Phase 5 の記録」
- Buildpacks の arm64: [ADR-0144](../adr/0144-one-architecture-per-cluster-with-multiarch-platform-images.md) の「再調査」
