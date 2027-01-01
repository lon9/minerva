# クラウド3クラスタ検証環境（OCI）+ arm64 対応 実装TODO

> **OCI のアカウント停止により中断（2026-12-09。異議申し立ても拒否）。以降は [Vultr 版](./vultr-multicluster-test-env-implementation-todo.md)で続ける。** この文書は Phase 0〜5 の記録として残す。deploy/infra/oci/（削除済み）は 2026-12-10 に `deploy/infra/vultr/` へ移して Vultr 用に書き直した（`wire/`・`values/`・README は移動のみ。OCI 時代の Tofu は `git show 141dcc13:deploy/infra/vultr/main.tf`）。本文中の deploy/infra/oci/ は移動前の場所（リンクは移動先に直した）で、README の確認の記録は `deploy/infra/vultr/README.md` に残っている。OCI 版のコスト分析と予算アラートの確認（Phase 6）は、アカウント停止で**実施不可**。

[multicluster-cloud-test-plan.md](../design/multicluster-cloud-test-plan.md) の計画と、arm64 / マルチアーキ対応を **1 つの作業の流れ** にまとめたチェックリスト。現状の調査は [arm64-readiness-inventory.md](../spikes/arm64-readiness-inventory.md)。

作成日 2026-11-24（統合 2026-11-25）。**Phase 0・1 完了。Phase 2 はローカルの分まで完了（GitHub の CI は未実行）。Phase 3 は、複数台や公開レジストリが要る確認を除いて完了。Phase 4 は arm64 の 1 台で完了（2026-11-26）。Phase 5 の前の、手元の 2 台での通し（helmfile から bootstrap まで）は完了（2026-11-27）。Phase 5 は完了（2026-11-28。同じ日の 2 回目の窓で、不具合の修正を OCI で再確認した）。Phase 6 は一部完了**。

## 進め方の原則（費用を最小にする）

1. **課金されない作業を先に全部終える**（コード、イメージ、IaC の骨組み、ローカル検証、CI）。クラウドで見つかる問題を、手元で先に潰す。
2. **課金の前に、無料枠の Arm 1 台で確かめる**（Phase 4）。OCI の Always Free の Arm A1 は月 1,500 OCPU 時間と 9,000 GB 時間（常時稼働なら 2 OCPU / 12GB 相当）まで（2026-11-25 に[公式ドキュメント](https://docs.oracle.com/en-us/iaas/Content/FreeTier/freetier_topic-Always_Free_Resources.htm)で確認）。
3. **課金される 3 台は 1 回の窓で立てて、すぐ消す**（Phase 5〜6）。段階 A（全台 amd64）と段階 B（w2 だけ Arm）に分けず、**最初から混在**（Platform = E4、w1 = E4、w2 = A1）にする。w2 の A1（3 OCPU / 16GB）は常時稼働の無料相当（2 OCPU / 12GB）を超えるが、無料枠は月の時間数なので、短い窓なら収まる見込み（3 日で 216 OCPU 時間と 1,152 GB 時間。Phase 4 の使用分も同じ月の枠に入る）。コンピュートの課金は E4 の 2 台だけの見込み。ブートボリュームの無料分は合計 200GB で、100GB × 3 台だと超過分は課金される。
4. 立てている間は、確認の順序を決めておき、無駄なアイドルを作らない。終わったら `tofu destroy`。

費用の目安（要確認）: E4（3 OCPU / 16GB）は 1 台約 $0.10/時、2 台で約 $0.2/時（約 $5/日）。3 日の窓で約 $15。Free Trial の期限は **2026-12-23**（利用者の確認）。Pay As You Go へは切り替え済み。**切り替え後に残りのクレジットが使えるかは、公式ドキュメントに記載が無い（未確認）。** クレジットを超える利用は課金されるので、コンソールで残高を確認し、クラウドの作業（Phase 5〜6）は期限内に入れる。

## 方針（2026-11-24 合意）

- **事業者は OCI 一本**（ホームリージョン東京）。IaC は OpenTofu（`oracle/oci` + Cloudflare）、deploy/infra/oci/。
- **A 案: 1 クラスタ = 1 アーキテクチャ**。クラスタに `arch` を持たせ、ビルダーと run イメージはそのアーキテクチャに揃える。Project の移動は同じアーキテクチャのクラスタ間に限る。テナントのアプリをマルチアーキでビルドする案（B）は、必要になってから足す。
- **自前イメージはマルチアーキのマニフェストリスト（1 つのタグ）**。Go は `GOARCH` でホスト上でクロスコンパイルし、Dockerfile は `COPY` だけ（QEMU を使わない）。
- **CI は「クロスビルド + 静的検査」だけ**。arm64 の起動確認と Kind は手動（`workflow_dispatch`）とローカル、通し確認は実機。arm64 ランナーは amd64 と同じ無料分を使う。
- Buildpacks のビルダーは amd64 のみ。arm64 クラスタでは Dockerfile 経路（BuildKit）だけ。
- 認証情報（API キー、秘密鍵、Cloudflare のトークン）は環境変数かリポジトリ外のファイルだけ。検証専用のコンパートメント（例 `minerva-test`）を作る。

## 手段

| 範囲 | 手段 |
|---|---|
| VM、VCN、NSG、固定 IP、DNS | OpenTofu |
| OS 層（k3s、Cilium、gVisor） | cloud-init（Tofu が渡す） |
| クラスタ前提部品 | `deploy/cluster/*` のスクリプト（冪等） |
| Helm リリース | helmfile |
| クラスタ間の配線 | `wire.sh`（冪等。Tofu からは呼ばない） |
| 全体の入口 | `make` の薄いターゲット |

## Phase 0: 決定と手作業（費用 $0）

- [x] ADR を書く: [ADR-0144](../adr/0144-one-architecture-per-cluster-with-multiarch-platform-images.md)（proposed）。A 案、Buildpacks の扱い、CI の分担、混在構成の検証を記した
- [x] OCI: Free Trial の期限を確認（2026-12-23）。Pay As You Go へ切り替え済み（2026-11-25）
- [x] OCI: コンソールでクレジットの残高を確認する（2026-11-25、Pay As You Go への切り替え後で残高 ¥33,000。利用者の確認）
- [x] OCI: 予算アラートを設定する（2026-11-25、利用者の確認）
- [x] OCI: コンパートメントを作成する（`minerva-test` が ACTIVE。2026-11-25 に API で確認）。OCID は Phase 3 で `terraform.tfvars`（git 管理外）に書く
- [x] OCI: API キーを発行する（リポジトリ外の `~/.oci/config` の `DEFAULT` プロファイル、`ap-tokyo-1`。2026-11-25 に OpenTofu 1.13.9 の data source で疎通を確認）
- [x] OCI: 東京で `VM.Standard.E4.Flex` と `VM.Standard.A1.Flex` の上限（サービス制限）を確認（2026-11-25、AD は `AP-TOKYO-1-AD-1` の 1 つ。コア: `standard-e4-core-count` = 100、`standard-a1-core-count` = 250。メモリ: `*-memory-count` はどちらも 1666）。必要な量に足りる。上限は在庫を保証しない。コンパートメントのクォータは未確認
- [x] Cloudflare: 検証用サブドメインのゾーンと API トークン（DNS 編集のみ）
  - [x] ゾーンを決める（ネームサーバーが Cloudflare であることを 2026-11-25 に確認）。サブドメインは `minerva-test.<zone>`。値は `terraform.tfvars` の `platform_domain` に入れる
  - [x] API トークンを発行し、`~/.config/minerva/cloudflare.token`（モード 600）に置く。2026-11-25 に、有効であること、見えるゾーンが対象の 1 つだけであること、DNS レコードを読めることを確認した（書き込みは 2026-11-26 の Phase 4 の apply と destroy で確認した）。有効期限は無いので、検証後に削除する
- [x] 管理者 IP（SSH と kubectl の送信元）を決める: 家庭の回線の `/32`。値はリポジトリに書かず、`terraform.tfvars` に入れる。回線の IP が変わったら更新して apply する

## Phase 1: アーキテクチャ依存の除去（費用 $0、amd64 のままでも害が無い）

**完了（2026-11-25）。**

- [x] zot のイメージ名を `ghcr.io/project-zot/zot` に変える。`versions.env`、`stack-values/zot.yaml`、`chart_test.go`、`e2e/own_registry_digest_test.go`。linux/amd64 のマニフェストは旧イメージと同じ digest。`chart_test.go` の値はチャートへの入力なので、RED にはならない
- [x] build-controller にクラスタの arch を設定する（`BUILD_CONTROLLER_ARCH`、Helm の `config.arch`、既定 `amd64`）。arm64 では Buildpacks のイメージ設定を不要にし、Buildpacks の Build を `SourceUnsupported` にする
  - 当初の「`runImagePlatform` を設定値にする」は行わない。arm64 は Buildpacks を拒否するので、run イメージの取得は amd64 クラスタでしか動かない。`linux/amd64` の固定と `scripts/spike/faas/s5-build.sh` はそのまま
- [x] クラスタの `arch` は `clusters[].arch`（必須、`amd64` か `arm64`）に持つ。マイグレーション `000008` を直接編集した。**既存の project の DB は作り直す**
  - [x] `ListClusters` が返し、Operator Console の一覧に表示する。`Project` と `Environment` は出力専用の `cluster_arch` を返す
  - [x] Placement は変えない（2026-11-25 決定）。Project は作成時に 1 クラスタに固定され、移動もできないので、Project の arch は配置先クラスタの arch。作成前の Project に arch は無い。混在構成で w2 に配置するには、w1 を `DRAINING` にする
- [x] arm64 クラスタでは Buildpacks を選べないようにする（2026-11-25 決定: 画面 + API で拒否）
  - [x] Console: ビルドと自動ビルドは BuildKit だけを出す。Function はビルド済みイメージだけを出し、インラインのエディタからはデプロイできない
  - [x] API: `TriggerBuild`（Function のソースデプロイを含む）は `INVALID_ARGUMENT`。`auto_build.builder` の `buildpacks` は `INVALID_ARGUMENT`、空は `buildkit` として保存する
  - [x] 最後の防御として build-controller でも拒否する
- [x] Kind（`minerva-dev` だけ、2026-11-25）で確認: project-admin、build-controller、build-admin、application-admin、function を再デプロイした。`default` クラスタを一時的に arm64 にして、`Project` と `Environment` の `cluster_arch` が arm64 になること、`builds trigger --builder buildpacks`、Git からの `functions deploy`、`auto_build.builder=buildpacks` が `InvalidArgument` になること、空の builder が `buildkit` で保存されることを CLI で確認し、amd64 に戻した。Build は 1 件も作られなかった
  - 確認していないもの: Console の画面（web-console は再デプロイしていない。vitest のみ）と、arm64 の build-controller の実動作（単体テストのみ）
  - 既存の開発用 project DB は、作り直さずに次の SQL で修正後のマイグレーションと同じ定義にした: `ALTER TABLE clusters ADD COLUMN arch TEXT NOT NULL DEFAULT 'amd64' CHECK (arch IN ('amd64','arm64')); ALTER TABLE clusters ALTER COLUMN arch DROP DEFAULT;`。DB を直してから、新しいイメージと `clusters[].arch` を同時に反映する（旧イメージは `arch` を未知のキーとして拒否し、新イメージは `arch` が無いと起動しない）

## Phase 2: マルチアーキのイメージと CI（費用 $0）

**ローカルの分は完了（2026-11-25）。CI は定義を書いただけで未検証。ghcr.io への push は 2026-11-27 に完了。**

- [x] `mk/image.mk` を `PLATFORMS` 対応にする
  - [x] Go を `GOARCH` ごとにクロスコンパイル（`tmp/image-<svc>/linux_<arch>/<svc>`）
  - [x] `deploy/images/service/Dockerfile` と `cmd/registry-s3-credentials/Dockerfile` は `TARGETARCH` でバイナリを選ぶ（`RUN` は無し）
  - [x] `docker buildx build --platform` で束ねる。**既定はホストのアーキテクチャ 1 つ**で `--load` する（`redeploy.sh` と `stack.sh` の `kind load` がそのまま使える）。複数を指定すると OCI アーカイブ `tmp/oci/<name>.tar` に出力し、`IMAGE_OUTPUT=--push` で push する。当初案の「既定は両アーキテクチャ」はやめた
- [x] `web-console` と `operator-console` の node ステージを `FROM --platform=$BUILDPLATFORM` にする。最終ステージの `RUN chown` は arm64 だと QEMU で実行されるので、`COPY --link --chown=101:101` に置き換えた。`operator-console` は `make` の対象外なので、`docker buildx build` で amd64 をビルドし、ディレクトリの所有者と `config.json` の生成を確認した（arm64 は未確認）
  - `--link` と `$BUILDPLATFORM` は BuildKit が必要。`web-console` のコンテナテストは、testcontainers の従来型ビルダーから `docker buildx build` に変えた
- [x] `function-invoker` イメージも同じ流れ（`IMAGE_SERVICES`）
- [x] 1 サービスの所要時間: project-admin の両アーキテクチャで約 73 秒（amd64 のビルドキャッシュあり、他に重い処理なし）。全 35 イメージは合計 76 分で、中央値は 1 件 59 秒。合計の大半は Kind 2 クラスタと同時に走らせて過負荷になった時間（1 件で最大 687 秒）
- [x] 静的検査 `scripts/check-image-arch`（Go、テストあり）: OCI アーカイブに指定のプラットフォームのマニフェストがあり、バイナリの ELF ヘッダが一致するか
- [x] arm64 の起動確認 `scripts/smoke-image-start.sh`: 全 35 イメージ（33 サービス、registry-s3-credentials、web-console）が QEMU で起動し、設定が無いという自分のエラーで終了した。全件が静的検査にも合格した
  - **起動確認はアーキテクチャの一致を保証しない。** amd64 のホストは、arm64 イメージ内の amd64 バイナリもそのまま実行する（実際に確認した）。一致は静的検査で見る
- [ ] CI: `changes` の `images` フィルタとジョブ `images-multiarch` を追加した。actionlint v1.7.7 と `scripts/check-ci-filters` は通る。**GitHub 上では未実行**
- [ ] CI: arm64 の起動確認は別ファイル `.github/workflows/images-arm64.yml`（`workflow_dispatch` のみ）にした。`ci.yml` に足すと、手動実行で CI 全体が走るため。kindnet のみの Kind で 2 サービスを起動する（`scripts/smoke-image-kind.sh`）。actionlint は通る。`smoke-image-kind.sh` はローカルの Kind（amd64）で確認した。**ワークフローは GitHub 上では未実行**
  - arm64 の標準ランナー `ubuntu-24.04-arm` はプライベートリポジトリでも使え、料金は含まれる利用枠（Free は月 $12 分）から引かれる。単価は arm64 が $0.005/分、x64 が $0.006/分（2026-11-25 に [GitHub のドキュメント](https://docs.github.com/en/billing/concepts/product-billing/github-actions)で確認）
- [ ] CI の所要時間と使用分数を記録し、無料分に収まるか確認（このブランチの CI の実行は無い。他のブランチの CI は開始直後に失敗している。**原因は GitHub の利用上限に達したこと**（2026-11-27、利用者の確認）。2026-11-23 の実行の注記は「直近の支払いが失敗したか、利用上限の引き上げが必要」で、ジョブが開始されていない（2026-11-26 に `gh run view` で確認）。**来月（2026-12）まで復旧しないので、CI の 3 項目はそれまで進められない。** Free Trial の期限（12-23）より前なので、Phase 5 は CI を待たずに準備できる。ただし、イメージの push は手元から行う）
- [x] マルチアーキのイメージを `ghcr.io` へ push した。**非公開で、`ghcr.io/lon9/minerva` に置く（2026-11-27、利用者の決定）。** `IMAGE_REGISTRY` の既定値の `ghcr.io/minerva` は、他人のアカウント `minerva` の名前空間なので使えない（2026-11-27 に GitHub の API で確認）
  - [x] 35 個すべて（タグ `0.1.0`、コミット `f25266f2` からビルド。`function-trigger-dispatcher` は `f4455985` で push し直した）。Kind を停止した状態で、ビルドと push は 902 秒。35 個とも linux/amd64 と linux/arm64 があり、認証なしの取得は拒否される。**コードを変えたら push し直す**
  - 調査（2026-11-27、[GitHub の料金](https://docs.github.com/en/billing/concepts/product-billing/github-packages)と [Container registry](https://docs.github.com/en/packages/working-with-a-github-packages-registry/working-with-the-container-registry) のドキュメント）: Container registry の保管と転送は、現在は無料。利用上限に達した状態で push できるかは、記載が無い（未確認）。認証は personal access token (classic) だけで、push は `write:packages`、pull は `read:packages`。初回の公開範囲は private
- [x] 非公開イメージをノードが取得できるようにする（2026-11-27、利用者の決定: ノードの k3s `registries.yaml`。`imagePullSecrets` は使わない）
  - [x] `wire.sh registry-auth [CLUSTER...]`。`pre-helm` に含めた（最初の helmfile の前）。対象は `ghcr.io` だけで、mirror は設定しない。トークンは SSH の標準入力で渡し、Tofu の state と cloud-init には入れない
  - [x] `values` と `pre-helm` は `MINERVA_IMAGE_REGISTRY` が必須になり、`ghcr.io/minerva`（他人の名前空間）は拒否する。以前は未設定だとこの名前空間が使われた
  - [x] 使い捨ての k3s v1.37.0 コンテナと、認証と TLS を付けた仮のレジストリで確認（この予行では `ghcr.io` と arm64 は対象外。詳しくは README）
  - **制約:** containerd は、この認証を `ghcr.io` からのすべての Pod の取得に使う。classic トークンの `read:packages` は、読める範囲を自分たちのイメージに限れない。テナントが利用者本人だけの検証に限る
- [x] **利用者の作業:** classic の personal access token を 2 つ発行した（2026-11-27）。`write:packages` は手元の `docker login ghcr.io`、`read:packages` は `~/.config/minerva/ghcr-pull.token`（モード 600）
- [x] 小さいイメージ 1 つ（`function-invoker`）を両アーキテクチャで push した（2026-11-27、利用者の許可後、約 22 秒）。階層付きの名前 `ghcr.io/lon9/minerva/<名前>` は使え、CI の利用上限に達した状態でも push できた（`images` は `registry-s3-credentials` を含まない）
  - [x] `docker buildx imagetools inspect` で linux/amd64 と linux/arm64 を確認。認証なしの取得は HTTP 401
  - [x] 本物の `ghcr.io` からの取得を、使い捨ての k3s コンテナ（amd64）で確認した。認証の無いノードは匿名トークンの取得が 401 で失敗し、`registry-auth` を実行したノードは取得して起動した。**arm64 のノードからの取得は未確認**
- [x] 構成が参照する自前イメージが push の対象に含まれること（2026-11-27、Go のテスト。Platform と workload の描画結果が参照する 35 個は、push する 35 個と一致。helmfile にイメージの上書きは無い）

## Phase 3: IaC の骨組みと、起動前のローカル検証（費用 $0）

deploy/infra/oci/ を作る。移植元は履歴の `216d905a`（`git show 216d905a:deploy/infra/hetzner/<path>`）。確認済みの範囲は [README](../../deploy/infra/vultr/README.md#what-is-verified)。

- [x] `versions.tf`、`mise.toml`、`.gitignore`（`*.tfstate`、`*.tfvars`、`.terraform/`）。`oracle/oci ~> 9.15`、`cloudflare ~> 5.29`
- [x] `variables.tf`: クラスタごとの `shape`・`ocpus`・`memory_gb`・`arch`・`boot_volume_gb`（`clusters` の map。キー `platform` が Platform）、管理者 IP（IPv4 の /24 以下だけ）、`platform_domain`、コンパートメント OCID、各バージョン
- [x] `main.tf`: VCN、公開サブネット、インターネットゲートウェイ、ルートテーブル、NSG、VM、Reserved Public IP、cloud-init の注入、Cloudflare の A レコード。**VCN の既定のセキュリティリストも管理する**（既定は SSH を全体に開け、NSG の制限が効かない）
- [x] `cloud-init.yaml.tftpl`: OS 側の iptables の `INPUT`・`FORWARD` の拒否ルールの削除、gVisor は `$(uname -m)`、起動直後は固定 IP がまだ無いので外部への疎通を待つ
  - **移植元の誤り**: k3s は既定で `--anonymous-auth=false`。`anonymous-auth=true` が無いと、匿名の JWKS 取得は 401 になる（k3s v1.37.0 で確認）
  - gVisor の `gvisor.tar.bz2` は x86_64・aarch64 とも 200（2026-11-25）。11-24 に 404 だったのは URL の形の違いと考えられる（個別ファイルの URL は今も 404）
- [x] `outputs.tf`、`terraform.tfvars.example`、`README.md`
- [x] `tests/network.tftest.hcl`（先に書いて RED を確認、16 件）。1 台だけの構成（Phase 4。workload だけ、Platform だけの両方）も plan できる。Caddy の導入は k3s の後（Caddy の失敗で k3s が入らなくなるのを防ぐ）
- [x] 実際の API に対する `tofu plan`（2026-11-25、読み取りのみ。SSH 鍵・メール・管理者 IP は仮の値）: 49 件を追加する内容で通った。E4 は `Canonical-Ubuntu-24.04`、A1 はその aarch64 版が選ばれる。`terraform.tfvars` はまだ作っていない（OCID などは Phase 4 の前に書く）
- [x] `tofu fmt -check`、`tofu validate`、`tofu test` が認証情報なしで通る（`make cloud-test-check`）
- [x] 描画した cloud-init の検査（2026-11-25、利用者の許可後）: 3 通り（Platform、staging の ACME を指定した Platform、workload）で、YAML と埋め込みマニフェストが読め、起動スクリプトは `sh -n` と `dash -n` を通る。user_data は base64 で最大 10.9KB。Caddy 2.11.9 のチェックサム一覧は両アーキテクチャとも SHA-512。この時点ではスクリプトの実行と、`caddy validate` による Caddyfile の検査はしていない（スクリプトは Phase 4 の arm64 で実行して確認した。**amd64 は未確認**） 2026-11-26: テンプレートの Caddyfile を `caddy_acme_ca` の有無の 2 通りで描画し（ホスト名は見本）、Caddy 2.11.9 の `caddy validate` を通した（整形の警告のみ）
- [x] `wire/` を移植し、`wire.sh` を冪等にする
  - 当初の「Kind マルチクラスタ（`stack.sh workload`）で確認」は行わない。開発スタックの `kube-clusters` と mTLS の Secret を上書きするため。代わりに使い捨ての k3s コンテナ 2 台（v1.37.0、Platform と w1、cert-manager）で、`trust`・`values`・`secrets`・`mtls` を 2 回ずつ実行した（2026-11-25）。Platform のトークンは w1 で `platform:system:serviceaccount:...` として認証され、audience 違いは 401。配った kubeconfig、証明書、CA は検証できた
  - `kubeconfigs`（SSH）と、arm64 の overlay の実クラスタでの適用は未確認（描画は Go のテストで確認）
  - `arch` を `clusters[]` と build-controller の `config.arch` に反映する
- [x] 計画書 §7 の 2（初回イメージの取得元）: `ghcr.io`。非公開で `ghcr.io/lon9/minerva`（2026-11-27 決定、Phase 2）
- [x] 計画書 §7 の 3: `releases-platform.tsv` と `platform-cluster.yaml.gotmpl`。除くのは workload 専用の controller 6 件。paas-crds と workload-rbac は Platform にも要る。`helmfile list` で確認（`sync` は未実施）
- [x] 共通 values を作る（2026-11-26、利用者の決定: 雛形と生成器をリポジトリに置き、描画結果と秘密はリポジトリ外の状態ディレクトリに出す）。4 層で、dev の `stack-values` をイメージ名と Hydra の issuer だけ書き換えた土台、deploy/infra/oci/values/ の共通の上書き、`wire.sh values` のクラスタごとの上書き、bootstrap が得る値。Platform と workload 1 台の全リリースを `helm template` で描画する Go テストがあり、Kind 専用の設定が残ると失敗する。見つかって直したもの: **どのチャートにも Hydra の公開ルートが無かった**（Traefik に `/oauth2/`・`/.well-known/`・`/userinfo` だけを通すルートを追加。管理 API は出さない）
- [x] 前提部品と bootstrap の手順（2026-11-26）: `wire.sh` の `prereqs`、`pull-credentials`、`bootstrap`、`apply-bootstrap`。秘密の生成と bootstrap は dev の `stack.sh`・`bootstrap.sh` を再利用する
- [x] Platform 側の Kind での通し（2026-11-26、専用の使い捨てクラスタ）: `prereqs platform` と Platform の helmfile で 47 リリースが入り、Ready でないのは bootstrap 待ちの `zot` だけ。Hydra の公開エンドポイント、Console、テナント NATS の名前解決と TLS の名前検証を確認した。置き換えた点と未確認は deploy/infra/oci/README.md。この時点で workload の `prereqs` と helmfile、`pull-credentials`、`bootstrap` は未実行
- [x] workload 側の Kind での通し（2026-11-26、専用の使い捨てクラスタ、作り直した自作イメージ）: `values`、`mtls`、`prereqs w1`、workload の helmfile で 16 リリースが入り、全 Pod が Ready になった。`mtls` と `prereqs` は 2 回目も成功。**見つかった不具合: `prereqs` が Secret `monitoring/alertmanager-webhook` を作らず、helmfile が `prometheus` で止まる**（直した）。リリースの Pod が必須とする Secret が、チャートか `wire.sh` で必ず作られることをテストで固定した。置き換えた点は deploy/infra/oci/README.md。この時点で `pull-credentials`（k3s のパス）と `bootstrap`（ログイン済みの Operator が要る）は未実行。`pull-credentials` は Phase 4 の実機で確認した。**`bootstrap` は未実行**
- [x] ノード上の Caddy による TLS 終端。**HTTP-01 に変更**（2026-11-25 決定、ADR-0145）。cloud-init が入れる（Phase 4 の arm64 で起動と証明書の取得を確認した。**amd64 は未確認**）
- [x] 計画書 §7 の 5・6: 2026-11-25 決定・実装（ADR-0145）
  - [x] ワークロード側の 4 プロセス: `<SERVICE>_PLATFORM_CA_FILE`（`pkg/platformtls`）で TLS と私設 CA。**gRPC クライアントがすべて平文で、TLS の 8002 に接続できなかった**
  - [x] iam-admin: `IAM_ADMIN_CLUSTER_CA_FILE`
  - [x] チャート: CA の ConfigMap のマウント。Traefik に `publicDomain`（公開用の Host が `minerva.example` 固定だった）と、8002 の `RegistryService/DeleteTag` のルーター（無かった）
  - この時点の確認は Go とチャートのテストだけ。実際の 8002 の接続は 2026-11-27 の手元の通しで確認した（下）。**そこで、8002 の証明書が返らない不具合が見つかった**
- [x] `make` の入口（`cloud-test-check`、`cloud-test-plan`、`cloud-test-up`、`cloud-test-down`）と、実行の順序と起動直後の確認（README）。通しの確認項目は Phase 5

### Phase 3 で分かった、起動前に残るギャップ

Phase 5 の前に、直すか、確認項目から外すかを決める。

- [x] Go の SDK と CLI の TLS 対応（2026-11-26 決定・実装）: エンドポイントが `https://host[:port]` なら、システムのルート CA で TLS 接続する。Kind の Traefik の前に Caddy 2.11.9 を置き、unary の呼び出しとエラーを確認した。この時点でサーバーストリーミングは未確認（下の `notification watch` の項目で確認した）
- [x] ワークロードの orchestrator の監査記録を TLS で送る（2026-11-26 実装）: 監査クライアントに CA の設定、8002 に `AuditIngestService` のルーター。テストは通るが、2 クラスタでの通しは未実施
- [x] テナント NATS（4222）の信頼（2026-11-26 決定: 公開 CA の証明書を cert-manager の DNS-01 で取る）。Platform の CoreDNS が `nats.<domain>` を NATS の Service に向けるので、クラスタ内のクライアントは INFO-first のまま公開名で検証できる。Traefik 経由のテナントは TLS-first（サーバーは `handshake_first: auto`）。名前解決と検証は Kind で自己署名の発行者を使って確認した。**DNS-01 の発行は未確認**
- [x] ワークロードクラスタの cert-manager と DNS-01 用のトークン（2026-11-26）: `wire.sh prereqs <id>` が行う。Platform も NATS の証明書のために同じトークンを持つ。**実行は未確認**
- [x] Caddy を通すと、web のレート制限が Caddy のアドレスを数える可能性がある（`forwardedHeaders.trustedIPs` を含めて実機で確認）
  - [x] **実際に Caddy のアドレスを数えるので直した**（2026-11-26）。chart の `webClientIPDepth`（既定 0、OCI の Platform だけ 1）で、web の送信元 IP 単位の 5 つ（login、registry、storage-s3、webhook、workload-identity-exchange）が `X-Forwarded-For` の右端を数える。目印（`# minerva:web-client-ip`）の無い web のレート制限があるとテストが失敗する
  - [x] 使い捨ての Kind（1 ノード）で確認: 実際の chart と Platform の値、Caddy 2.11.9（ノードのネットワークで `127.0.0.1:8000` へ転送、証明書は内部 CA）。1 つのクライアントが login に送り続ける間、別のクライアントの毎秒 4 件は、修正前が 20/20 で 429、修正後が 20/20 で通過。相手のアドレスを XFF に偽装しても結果は同じ。**Traefik が Caddy の接続元を信頼していないと、20/20 で 429 に戻る**
  - [x] 実機（2026-11-26、Phase 4 の arm64）: Traefik に見える接続元は `cilium_host` のアドレス（`10.42.0.0/16` 内）。クライアントのアドレスは `X-Forwarded-For` の右端に届き、偽装した値は残らない。**レート制限そのものの測定は Kind だけ**
- [x] **Phase 5 の bootstrap の前提（2026-11-27）:** OAuth クライアントに `https://console.<domain>/iam/login/callback` を登録し（利用者の作業）、`login.env` を状態ディレクトリ（`~/.local/state/minerva/oci-mc/bootstrap/`、モード 600）に置いた。開発スタック用の `login.env` のコピーで、Google と GitHub の両方を含み、最初の Operator は `google`。必要なキーがあることだけを確認した。**この URL でのログインは未確認**
- [x] Caddy 越しのサーバーストリーミングを実機で確認する（2026-11-28。下の項目）
  - [x] 上の Kind の構成で確認（2026-11-26）: 1 秒ごとに 5 件を送る代用のバックエンドで、HTTP/1.1 と HTTP/2 のどちらにも、約 1 秒間隔で 1 件ずつ届いた。この時点で、実サービスの Connect のストリーム（`notification watch`）と、長時間の無通信は未確認
  - [x] 実サービスの `notification watch`（2026-11-26）: 手元の Caddy 2.11.9（cloud-init と同じ `reverse_proxy 127.0.0.1:8000`、証明書は内部 CA）を Kind の開発スタックの Traefik の前に置き、Caddy 経由と直接接続を同時に動かした。5 秒間隔の 3 件は、どちらにも送信から約 0.3 秒以内に 1 件ずつ届いた。6 分間の無通信のあとも接続は生きていて、次の通知が届いた。以前の「何も出ずにタイムアウト」は再現しなかった（原因は特定していない）
  - [x] ノード上の Caddy 越しの確認と、6 分を超える無通信（Phase 5）（2026-11-28: Platform ノードの Caddy を経由する `notification watch`。約 10 分の無通信の後の通知が、約 1 秒で届いた。ログの `follow` も同じ経路で届いた）
- [x] カスタムドメインの確認に使う `routing-probe.apps.<domain>` の DNS レコードが無い（apps ドメインはクラスタごと）。向き先を決める
  - 調査（2026-11-26）: 利用者に案内する CNAME の先は `Application`・`Function` の `status.hostname` なので正しく、足りないのは探針の名前だけ。ADR-0104 は探針を「そのクラスタの apps ドメイン内」とするが、routing-admin の apps ドメインは全体で 1 つ（`apps.<domain>`）。案: (a) `routing-probe.apps.<domain>` に全 workload の IP の A レコード（Tofu だけ。サブドメインは確認できる。**apex は全 IP を案内するので確認の対象から外す**）、(b) クラスタごとの探針（コードと ADR の変更）、(c) Phase 5 ではカスタムドメインを確認しない。**(a) に決定（2026-11-26、利用者）。** Tofu の `cloudflare_dns_record.routing_probe` を追加した（`tofu test` で先に RED を確認、18 件通過）。**未 apply**
- [x] workload クラスタのサービスはトレースを送らない（`otlpEndpoint` は Platform のリリースだけ）→ **仕様どおりで、変更しない**（2026-11-26）。[ADR-0131](../adr/0131-workload-clusters-export-traces-directly-to-the-platform-collector.md) で Platform に送るのは workload の Traefik だけ（`otlp.<domain>:8002`、mTLS、`minerva.cluster.id` 付き）。controller は [ADR-0099](../adr/0099-multi-cluster-observability-data-stays-in-workload-clusters.md) §3 でクラスタ内に留め、この構成にはクラスタ内の collector が無いので送らない。描画テストで固定した。**実機の送信は未確認**。なお ADR-0131 が「controller はスパンを作らない」とした後に、Platform への gRPC クライアント（監査、通知、認証）には `otelgrpc` が付いている。controller のスパンも集めたくなったら、新しい ADR にする

### Phase 5 の前の手元の通し（2026-11-27、費用 $0）

使い捨ての k3s コンテナ 2 台（v1.37.0、amd64、Platform と w1）で、push 済みのイメージ（`0.1.0`）を使い、配線から `bootstrap` まで実行した（利用者の決定。`registry-auth` を本番と同じ経路で試すため、Kind ではない）。置き換えた点、確認の範囲、やり直し方は [README](../../deploy/infra/vultr/README.md#what-is-verified)。終了後に環境は削除した。

- [x] `trust`、`registry-auth`（実際の `ghcr.io`）、`values`、`secrets`、`mtls`、`prereqs`（Platform と w1）、`pull-credentials`（w1）。`kubeconfigs` と `pre-helm` は実行していない
- [x] DNS-01 の実発行（利用者の許可。Let's Encrypt の staging、実際の Cloudflare ゾーン）: テナント NATS の証明書と `*.w1.apps` のワイルドカード。終了後、`_acme-challenge` のレコードは残っていない。更新と本番の ACME は未確認
- [x] Platform（48 リリース）と w1（18 リリース）の helmfile。`bootstrap` の後、両クラスタの全 Pod が Ready
- [x] `bootstrap` と `apply-bootstrap`。ログインは代用の OIDC プロバイダ（**Google でのログインは未確認**）
- [x] w1 の Pod から 8002: `bootstrap` が配った認証情報で Hydra のトークンと JWKS、`DeleteTag` の認証、`AuditIngestService` への到達、`iam-authz` の mTLS
- [x] 見つけて直した不具合（どれも描画テストと Pod の Ready では分からなかった。先に失敗するテストを書いた）
  - `.env` が無い checkout では、`prereqs` が何も表示せずに終了する（[stack.sh](../../deploy/dev/cluster/stack.sh)）
  - `bootstrap` が、Platform に無い `build-controller` の再起動で止まる（[bootstrap.sh](../../deploy/dev/cluster/bootstrap.sh)）。**Phase 5 で必ず止まっていた**
  - **8002 が Traefik の組み込みの自己署名証明書を返し、ワークロードから Platform に接続できない。** 既定の `TLSStore` が、Platform に無いテナント用のワイルドカードを `defaultCertificate` に指定していて、`TLSStore` 全体が捨てられていた。Platform は `apps.defaultCertificateSecret` を空にした
- 代用構成だけの事象: k3s 標準の NetworkPolicy では `iam-admin` のマイグレーションが毎回接続を拒否された（10 秒遅らせると成功）。無効にして続けたので、**NetworkPolicy は適用していない**。Cilium で起こらないかは Phase 5 で確認する
- [x] **不具合（実装漏れ）: `function-trigger-dispatcher` がワークロードクラスタに入らない。** 修正した（2026-11-28）。進め方は TDD
  - **原因:** 設計は各ワークロードクラスタ（[ADR-0110](../adr/0110-function-triggers-http-and-schedule-first-pubsub-via-dispatcher.md)、[function-design.md](../design/function-design.md)）。[複数クラスタの分類表](./multi-cluster-helm-implementation-todo.md)が「Platform のみ」に `function（admin）` だけを書き、ディスパッチャをどちらの一覧にも載せなかった。単一クラスタは影響しない
  - [x] chart: `admin.enabled`（`false` でディスパッチャだけを描画）。`dispatcher.serviceAccount.create`（Kind の `wl2` は `workload-rbac` が ServiceAccount を作るので `false`）、`platformCA`、`dispatcher.config.natsTLSFirst`
  - [x] 一覧: `releases-workload.tsv` に `function` を足し、helmfile を作り直した。分類表も直した。機能の列は付けない（ディスパッチャの起動に必要なのは Function の CRD だけ）。`wl2` の値は `stack-values/clusters/wl2/function.yaml`
  - [x] Platform のディスパッチャを無効にした（deploy/infra/oci/values/function.yaml）。Platform の Tenant NATS の `clientFrom` から、同じクラスタ内のディスパッチャの許可を外した
  - [x] `bootstrap.sh`: `bootstrap_workload_sa` を、Deployment 名とリリース名が違う場合に対応させた。クラスタごとに `function-trigger-dispatcher-<id>` を作り、**サービス名は付けず** `function` グループだけで登録する（その名前を参照するコードは無い）。Platform にディスパッチャが無ければ、Platform 用は作らない。`wire.sh prereqs` と `stack.sh workload` は仮の Secret を作る
  - [x] 接続先（2026-11-28、利用者の決定で 8002 に経路を追加）: PubSub のテナント API は `ListTopics`・`ListSubscriptions`・`IssueCredentials` の 3 つだけを、ForwardAuth の後ろに置いた。ディスパッチャは私設 CA に対応していなかったので `FUNCTION_TRIGGER_DISPATCHER_PLATFORM_CA_FILE` を、Traefik の SNI ルーター越しの NATS 用に `FUNCTION_TRIGGER_DISPATCHER_NATS_TLS_FIRST` を足した。`platform-ca` は `function` の Namespace にも配る
  - [x] あわせて直したもの: `function` が両方の一覧に載ると、`lib.sh` が Platform の `function-admin` へのトレースの送り先を付けなくなる。除外の条件を消した
  - [x] 描画テストで、主な Deployment がどのクラスタにあるかを固定した
  - [x] 手元で確認（2026-11-28、利用者の決定で Kind のマルチクラスタ構成。手順と置き換えた点は [README](../../deploy/infra/vultr/README.md#what-is-verified)）: `wl2` のディスパッチャが 8002 の新しい経路で認証情報を取り、publish した 2 件が `wl2` の Function に届いた。**私設 CA の TLS と、NATS の TLS-first は Go のテストだけ**（Phase 5 で確認する）
    - 最初に使った既存の Project は削除依頼中で、`IssueCredentials` だけが拒否された（IAM は削除依頼中の Project に読み取りの権限だけを残す。仕様どおり）
    - Platform の `stack.sh up`（`bootstrap` の中）は、負荷による apiserver の応答タイムアウトで途中で失敗した。認証情報の発行は終わっていたので、Traefik と、失敗した `plugin-barman-cloud` だけを更新し直した
  - [x] イメージ: `function-trigger-dispatcher` をコミット `f4455985` からビルドし、タグ `0.1.0` を上書きして push した（2026-11-28、利用者の了承。linux/amd64 と linux/arm64。両方のバイナリは push 前に `check-image-arch` で確認し、認証なしの取得は拒否される）。同じタグを上書きしたので、以前の内容を取得済みのノードは取り直さない（OCI のノードは未作成）。この push の時点では、前回の push（`f25266f2`）以降、他のイメージに入るコードの変更は無かった（その後の `orchestrator` の変更は「窓の前に終える」を参照）

## Phase 4: 無料枠の Arm 1 台での事前確認（費用 $0、無料枠の範囲内）

3 台を立てる前に、cloud-init と arm64 の問題をここで潰す。無料枠（A1: 月 1,500 OCPU 時間と 9,000 GB 時間）に収まる 1 台（例 2 OCPU / 12GB）で行う。

**完了（2026-11-26、利用者の了承を得て実施）。** A1 2 OCPU / 12GB、ブート 50GB を、`w2`（workload）として起動し、作り直して `platform` としても起動した。インスタンスがあったのは約 16 分（13:50:54〜14:06:29 UTC）。確認の方法と範囲は [README](../../deploy/infra/vultr/README.md#what-is-verified)。

- [x] A1 の在庫を確認し、1 台作る（東京で在庫があり、約 40 秒で 15 リソースを作成。Cloudflare のトークンで DNS を書けることもここで確認できた）
- [x] cloud-init が通る（`done`、エラーなし。SSH の応答から約 80 秒）
- [x] OS 側の iptables が効いていないことと、NSG の疎通（管理者 IP から 22・6443。80・443 は待ち受けが無く refused、調べた他の 5 ポートは破棄）。再起動しても REJECT ルールは戻らない。**管理者 IP 以外からの遮断は試していない**
- [x] `runtimeClassName: gvisor` の Pod が起動する（クラスタ DNS、ClusterIP、外部への通信も通る）
- [x] k3s と Cilium が Ready
- [x] arm64 の自前イメージが起動する（`project-admin` は runc と gVisor で自分の設定エラーを出して終了、`web-console` は gVisor で 200）
- [x] 同じ 1 台を `platform` としても起動する（staging）。Caddy が起動し、5 つの公開名すべてで証明書を取得した
- [x] 見つかった問題を記録し、反映する。**`cloud-init.yaml.tftpl` に必要な修正は無かった**（確認済みになったコメントだけ直した）
  - cloud-init が `done` でも、Cilium の導入中でノードは NotReady だった。`wire.sh kubeconfigs` がノードの Ready まで待つようにした（テストあり。実機を消した後の変更で、Kind の API では動作を確認）
  - discovery の `jwks_uri` はノードのプライベート IP になる。workload が Platform の鍵を取るのは、同じ VCN にいることが前提（証明書の SAN と NSG の規則はある。**2 台間は未確認**）
- [x] 確認が済んだら destroy する（22 リソースを削除。インスタンス、ブートボリューム、予約 IP、VCN、`minerva-test` の DNS レコードが残っていないことを API で確認。インスタンスとブートボリュームは `TERMINATED` の記録のみ）

追加で確認したもの（Phase 5 の項目を、同じ 1 台で前倒し）:

- `wire.sh pull-credentials`: 実機の k3s で kubelet がプロバイダを読み込み、Pod の pull で Pod の ServiceAccount のトークン（audience `minerva-registry-pull`）を送った（相手は仮のレジストリ）
- Platform の Traefik だけを入れて、Caddy → Cilium の hostPort（`127.0.0.1:8000`）→ Traefik を確認した。Traefik に見える接続元は `cilium_host`（Pod CIDR 内）

**amd64（E4）の cloud-init は未確認。**

x86 側の cloud-init は、必要なら E4 の小さい 1 台（1 OCPU / 8GB）で 1〜2 時間だけ確認する（約 $0.05/時）。

## 他の TODO の残りで、この環境で確認するもの（2026-11-28 洗い出し）

`docs/todo/` の未チェック項目と、実環境で未確認という記述から、**実 DNS・実 TLS・公開 URL・別々の VM・実際のメタデータサービスが要るもの**を中心に選んだ。同日、[レビューの TODO](review-followup-implementation-todo.md) も対象に加えた。どちらもキーワード検索と該当箇所の読み取りによる洗い出しで、全項目の精読はしていない。**必須**は Phase 5 の窓で行う。**任意**は時間と準備ができた場合だけ行い、そのために窓を延ばさない。

### 窓の前に終える（費用 $0）

- [x] **テナント Pod から Platform の公開 IP への到達を塞ぐ設定を実装した（2026-11-28、利用者の決定: 案 A）。実装の時点では OCI の実機は未確認。**（同日の Phase 5 の隔離検査で、Platform の公開 IP の 80・443・4222 は到達可、6443・8002 は到達不可を確認した。下の「必須」の隔離の項目） SEC-018 に当たる。
  - **問題（コードを読んだ推定。到達そのものは試していない）:** `allow-egress-internet` の除外はプライベート帯とリンクローカルだけだった。テナントの通信はノードのアドレスで出る見込みで、Platform の NSG はそのアドレスに 6443・8002 を許可する。IMP-13 の起動時の検査は、クラスタ内では Service の IP を見るので通る。NSG はテナントとコントローラを区別できない。
  - **実装:** orchestrator の `PLATFORM_EGRESS_PORT_LIMITS`（chart の `config.egressPortLimits`）。指定した CIDR を `allow-egress-internet` の除外に入れ、`allow-egress-port-limited` で指定の TCP ポートだけを許可する。標準の NetworkPolicy だけを使う。`wire.sh values` が、Platform の公開 IP に 80・443・4222、各ワークロードのノードの公開 IP に 80・443 を渡す。IP の出力が無いと止まる。テナントの名前空間が使うのは 443 と 4222 で、8002 は使わない。
  - **確認（費用 $0）:** 先に失敗するテストを書いた。Go の単体テスト、envtest、chart と `wire.sh` のテストが通った。Kind の Cilium 1.20.2 に、`buildNetworkPolicies` が出力したポリシーを適用し（runc の Pod。`1.1.1.1/32` を 443 だけに制限）、`1.1.1.1:443` は到達可、`1.1.1.1:80` は到達不可、対照の `1.0.0.1:80` は到達可だった。適用前と、設定を外した後は、`1.1.1.1:80` に届いた。gVisor の Pod、別クラスタの公開 IP、自ノードの公開 IP では試していない。
  - 同じ確認で、`169.254.169.254:80` は **ポリシーが無くても** 到達不可だった。Kind のメタデータ検査は、遮断の証拠にならない。
- [x] **`orchestrator` のイメージを作り直して push した（2026-11-28、利用者の了承）。** コミット `f4cbcbc2` からビルドし、タグ `0.1.0` を上書きした（linux/amd64 と linux/arm64、`sha256:eabf8062b50ea47712533d2a2e00ee2c328ba94e5553cc532db6b9f5eed6507c`）。push 前に、`check-image-arch` に合格し、両方のバイナリに `PLATFORM_EGRESS_PORT_LIMITS` の文字列があることを確かめた。push 後に両アーキテクチャがあり、認証なしの取得が拒否されることを確かめた。イメージを起動しての確認はしていない。それより前の `0.1.0` はこの変数を無視する。**窓では、テナントの名前空間の `allow-egress-port-limited` にルールがあることを確かめる**（このルールを直接確かめた記録は無い）
- [x] `tenant-isolation-check` の values（`probes`、`httpProbes`）を w1・w2 用に用意する（2026-11-28）。内容は下の隔離の検査。IP と Environment は窓の中で決まるので、`wire.sh isolation-values` で生成する。事前の確認を含む手順は [README](../../deploy/infra/vultr/README.md#tenant-isolation-check)
  - 期待値と、クラスタ内の宛先が実際の chart の Service とポートにあることは、Go のテストで固定した（「到達不可」は、宛先の誤りでも合格するため）
  - Kind（Cilium、gVisor）で確認: 生成した values から OCI にしか無い宛先（Platform ノード、公開名）を除き、Kind のノードのアドレスをノードのプライベート IP にして `helm test` を実行し、全項目が `PASS`（自分の Function は 200、別 Environment は 403）。`kubernetes.default`、Prometheus、VictoriaLogs、ノードの 6443・10250 は、`default` の Pod からは届いた。`traefik-internal` は届かなかった。**OCI の宛先と、`wl2` では未実行**
  - その後、クラスタ内の「到達不可」の宛先に `alertmanager`、`workload-auth`、`traefik-metrics`、Traefik の 8002 を追加し、Kind で全項目が `PASS` した。役を入れ替えた実行で、各 Environment の待ち受け Pod が、自分の Namespace からは到達可、他方からは到達不可になることも確かめた（この実行の自分の Function は、Environment が停止中のため 404 で失敗した）。`traefik-internal`、`traefik-metrics`、`workload-auth` は `default` の Pod からは届かず、`port-forward` 経由で応答があった
  - 見つけて直した不具合: chart の `httpProbes` の例が `traefik-fn-internal` の 9082 を指していた（Service のポートは 80。9082 は Pod 側）。Kind で、例の URL は 2 件とも応答なしで失敗した
  - 見つけて直した不具合: 成功した検査 Pod が直ちに消え、`--logs` で合格の記録（`PASS` の行）を読めなかった（`hook-succeeded` を外した）
- [x] TST-03 の遮断の方法を決めて、手順を用意する（2026-11-28、利用者の決定: Tofu で Platform を隔離する）。`-var isolate_platform=true` で、Platform の ingress を管理者 IP の 22・6443・80・443 と、自分のアドレスの 80・443 だけにする。ピア向けのルールを外すだけでは足りない（80・443 は全世界向けで、registry、s3、api が通り続ける）。ノードの iptables は使わない。手順は [README](../../deploy/infra/vultr/README.md#platform-isolation-tst-03)。`tofu test`（モック）で残るルールを固定した。**OCI には未適用。ルールを外した後に確立済みの接続が残るかは未確認**（手順の中で Platform ノードの受信パケットを見て確かめ、残る場合は VM の停止に切り替える）
- [x] 任意の項目の利用者の作業（窓の前に行う分）: Git の push webhook に使うリポジトリと webhook の設定、GitHub App の作成（URL は検証用ドメイン。設定する値は [README](../../deploy/infra/vultr/README.md#order-of-a-full-run)）
  - [x] GitHub App を作成した（2026-11-28）。個人アカウントの非公開の検証専用 App `minerva-oci-test-d3e1c6`（開発用とは別）。GitHub の App Manifest で作成し、`bootstrap/github-app.env`（`GITHUB_APP_WEBHOOK_SECRET` を含む）と、秘密鍵 `~/.config/minerva/github-app-oci-private-key.pem` をモード 600 で保存した。保存した鍵で `GET /app` に認証でき、権限は Contents と Metadata の読み取りだけ、イベントは `push`、webhook の URL は `https://api.<domain>/webhooks/github-app`、インストール数は 0。**Setup URL、「Redirect on update」、インストール時の OAuth 認可が保存されたかは未確認**（この API では返らない）。App のインストールは、Console が起動する窓の中で行う。検証後に App と 2 つのファイルを削除する
  - [x] 使うリポジトリを決めた（2026-11-28、利用者の了承）: 新しく作らず、private の `minerva-samples` を使う。調べた時点で `.github/`、webhook、deploy key は無い。webhook の URL とシークレットは Application を作った後に決まるので、**設定は窓の中で行う**。deploy key、webhook、ブランチの追加は、その時に了承を取る。`main` は変えない
    - GitHub App は `minerva-samples` だけを対象にインストールする。private のデプロイは `applications/hello` と `functions/hello`（エントリポイント `Hello`、`--git-context-dir` はそれぞれのディレクトリ）。Function のソースのビルドは w1（amd64）で行う。この 2 つの今回のビルドは試していない
    - App の webhook の自動ビルドは、検証用ブランチに空のコミットを push して確認する
    - 通常の push webhook（`/webhooks/git/{application_id}`）は、**別の Application、読み取り専用の deploy key（SSH）、別の検証用ブランチ**にする。App の webhook は `github-app` の認証情報を使う Application だけをビルドするので（コードを読んで確認）、分けないと 1 回の push が両方の経路に届く
    - 検証後に、検証用ブランチ 2 本、リポジトリの webhook、deploy key、App のインストールを消す
- [x] 任意（GitHub App）: `application-webhook` の配線を確認して直した（2026-11-28）。抜けは 2 つあった。**クラスタでの確認はしていない**（Go と chart のテストだけ）
  - overlay: `write_github_app_overlay` は `application-admin` の分しか書かず、Kind でも OCI でも `/webhooks/github-app` は無効だった。`github-app.env` の `GITHUB_APP_WEBHOOK_SECRET`（任意）があれば、Secret `paas-system/application-webhook-github-app` と overlay を書く
  - RBAC（OCI のみ。コードを読んで確認）: `GitHubInstallation` は Platform のクラスタに置くが、その Role は `workload-rbac` の `application`・`webhook` の component の中にあり、OCI の Platform は有効にしていなかった。Role を別のテンプレートに分け、`components.githubInstallations` を追加した

### 必須

- [x] **テナントの隔離を実機で検査する**（w1 と w2 で `deploy/helm/tenant-isolation-check` の `helm test`。クラスタごとに、2 つの Environment とそれぞれの Function、待ち受ける Pod が要る。手順は [README](../../deploy/infra/vultr/README.md#tenant-isolation-check)）。出典: [application-execution](./application-execution-implementation-todo.md)「デプロイ後検査」の残り「本番クラスタでの実行」、[レビューの TODO](review-followup-implementation-todo.md) の IMP-12、統合ロードマップの IMP-12 の残り「実ワークロードと本番CNIでの確認」（2026-11-28: w1 は、Environment の役を入れ替えた 2 回とも 31 項目すべて PASS。事前に、閉じている宛先が応答することをノード、`default` の Pod、`port-forward` で確認した。自ノードの公開 IP の 6443・10250 はノードからも届かないので、どちらで拒否されたかは区別できない。自分の Function のプローブは `/` だとサンプルの 404 になるので、`/ping` に直した。w2 は未実行）（w2 も、同じ手順で 2 回とも 31 項目すべて PASS。サンプルの nginx は `/` に応答するので、値の書き換えは不要だった）
  - [x] クラウドのメタデータ（`169.254.169.254:80`、常時検査）。**Kind には実際のメタデータサービスが無いので、「到達不可」は遮断の証拠として弱い。** OCI では、先にノードから届くことを確認してから、テナント Pod で到達不可を確認する（w1・w2 とも、ノードからは到達でき、テナント Pod からは到達不可）
  - [x] 別 Environment、K8s API、kubelet、`internal` entryPoint、Platform の各サービスは到達不可。同一 Namespace、DNS、インターネット、S3、`api.<domain>:443` は到達可
  - [x] Platform の公開 IP とプライベート IP の 6443・8002・4222・443、自ノードの公開 IP とプライベート IP の 6443・10250（期待値: Platform の公開 IP は 80・443・4222 が到達可で、6443・8002 が到達不可。プライベート IP はすべて到達不可。自ノードの公開 IP の 6443・10250 は到達不可）。Platform の 6443・8002 は、先にノードから届くことを確かめる（届かないと、NetworkPolicy で拒否されたことの確認にならない）。自ノードの公開 IP の 6443・10250 は、NSG でも閉じている可能性があり、どちらで拒否されたかは区別できない場合がある（期待値どおり。自ノードの公開 IP の 6443・10250 はノードからも届かないので、拒否した層は区別できない）
  - [x] Function の内部経路（`httpProbes`: 自分の Function は 200、別 Environment は 403。本番 CNI で cilium-envoy の L7 が効くこと）
- [x] **実在の Let's Encrypt（staging）でカスタムドメイン**（サブドメインだけ）。公開 DNS、HTTP-01、cert-manager の自己チェック（この構成は LB が無いので、ノード自身の公開 IP への折り返し）、`cmctl renew` での更新。Application と Function の両方で行い、`IAM` モードでも `acme-challenge` が ForwardAuth に止められないことを確認する。出典: [routing](./routing-service-implementation-todo.md) の Phase S の未チェック項目と、Function のカスタムドメインの「実機確認は未実施」（2026-11-28、w1: web の Application と Function の 2 件が、`IAM` モードのまま HTTP-01 で発行された。HTTPS はトークンありで 200、なしで 401。`cmctl` の代わりに、同じ操作（Certificate の status に `Issuing` を追加）で更新し、シリアルが変わった。更新は約 7 秒で終わったので、認可が再利用された可能性が高く、**更新時に HTTP-01 が実行されたかは未確認**。確認後、ドメインと手で追加した DNS レコードは削除した）
- [x] **クラスタをまたぐ経路**（Phase 5 の動作確認と一緒に確認する）
  - [x] w1 の Pod から、workload entryPoint の `s3.`（mTLS）経由で Storage に届く（ビルドログの保管が使う経路）。出典: [multi-cluster-helm](./multi-cluster-helm-implementation-todo.md)「Storage の本番経路」（w1 の build-controller のビルドログの保管で確認。**この経路はクライアント証明書を要求しない**（認証は SigV4。chart のコメントどおりで、この項目の「mTLS」は誤り））
  - [x] w1 と w2 のノードが本物の zot から pull する。他 Project のイメージは、権限を付けると取得でき、付けないと拒否される（Phase 4 は仮のレジストリ）（w1 の pull は確認した。他 Project の拒否と w2 は未確認）（w1 の他 Project: `puller` を付けると、キャッシュを消した状態で pull できた。権限の無い参照は API（`builds trigger --existing-image`）が拒否し、取り消した後にキャッシュを消して Pod を作り直すと、zot が `401 Unauthorized` を返して `ImagePullBackOff` になった。w2 は未確認）（w2 の pull は、arm64 のビルドとリリースで確認した。他 Project の拒否は w1 だけで確認した）
  - [x] Cilium で NetworkPolicy が有効な状態で、ingest の経路の制限と、zot・registry-admin のノード向けの `ipBlock` が意図どおり働く（送信元が何に見えるかを記録する）。出典: [audit-log](./audit-log-implementation-todo.md) の「未検証・残る課題」(a)、[multi-cluster-helm](./multi-cluster-helm-implementation-todo.md) の「`ipBlock` が効くか未検証」、レビューの TODO の IMP-03（残りの「wl2 での確認」。この構成では w2）（2026-11-28: `notification-worker:9097`、`registry-admin:8103`、`zot:5000` は、許可していない Pod（`default`、`storage`）から接続できない。**`audit-writer:9096` はどの Pod からも接続できる**（下の「見つかった問題」10）。OCI の構成の NetworkPolicy に `ipBlock` は無い（ノードの pull は Caddy と Traefik を通る）。zot から見た送信元のアドレスは記録していない）（2026-11-28 の 2 回目の窓: 問題 10 の修正後の拒否と受け付け、zot から見た送信元を確認した。下の「OCI での再確認」）
  - [x] w2 の build-controller で、Build の admission を通す（レビューの TODO の IMP-18「wl2 での通し」）（2026-11-28: Git の Dockerfile のビルドと、既存イメージの指定の両方）
  - [x] w2 で、DB バックアップの資格情報が自 Project の prefix に限られ、他 Project の prefix は拒否される（レビューの TODO の IMP-11「wl2 への反映」）（w2 の一時資格情報で、自分の prefix の一覧・取得・書き込み・削除は成功し、w1 の別の Project の実在するオブジェクトの一覧・取得・書き込みと、バケット全体の一覧は 403。w2 の Database は正常で、WAL のアーカイブも成功していた）
  - [x] Google でのログイン（手元の通しは代用の OIDC プロバイダ）（Console のログインと、2 つの CLI のデバイスログイン）
- [x] **監査の `service_name` の一致**: `bootstrap` の後、`iam` と `project` の操作の監査記録が `audit list` に出る。出典: [audit-log](./audit-log-implementation-todo.md) の「残り」。レビューの TODO の IMP-26（監査の対象漏れ）の「実クラスタでの確認は未実施」も、対象の操作を行って確認する（IMP-26 の分は未確認）
- [x] **クラスタをまたぐ遅延の測定**: ForwardAuth（`workload-auth`）を含む追加遅延と判定キャッシュの命中率、Function の呼び出し認証の追加遅延。値を記録し、閾値を決める材料にする。出典: [function](./function-implementation-todo.md) の S8 (d)、[application-execution](./application-execution-implementation-todo.md) の「未測定」（2026-11-28、w1 のみ。下の「Phase 5 の記録」の表。Function の呼び出し認証だけの追加分は分けて測っていない。`IAM` モードの追加分の閾値は決定した（下の「Phase 5 の記録」の「閾値」））（2 回目の窓で、Function の呼び出し認証の追加分を w1 で測った。下の「OCI での再確認」。w2 は測っていない）
- [x] **Platform から apiserver の service proxy を通る読み取り**: ログの `follow`、メトリクス、Metering が Prometheus の `/api/v1/status/flags` を読めること。出典: [workload-observability](./workload-observability-implementation-todo.md) の残り (2)（本番規模の負荷は対象外）、[metering](./metering-service-implementation-todo.md) の「未確認」（2026-11-28、w1: Function のログの `follow` は、記録の約 8〜9 秒後に届き、起動し直した Pod の分も続いた。メトリクス（request-rate、latency-p95、cpu、memory、ready-replicas）は読めた。04:00Z の期間の収集は、build、database、registry、storage、w1 の workloadobs で成功した。`/api/v1/status/flags` は、失敗すると出る警告が 150 分間に 1 件も無いので、読めていると判断した（ログによる間接的な確認）。w2 の workloadobs に成功の記録が無いのは、その期間に w2 のワークロードが無かったためと推定する（ハートビートは w1 と同じ 120/120。未確認））
- [x] helmfile で空のクラスタに初回構築する（Phase 5 の `sync` そのもの。レビューの TODO の IMP-74 の残り (b)「実クラスタでの初回構築の通し」）（Platform、w1、w2 とも 1 回の `sync` で終了コード 0。bootstrap 待ちのリリースは README のとおり）
- [x] （2026-11-28 に実施。NSG のルール削除では確立済みの接続が残ったので、Platform の VM を停止して測った。約 13 分の不通。時系列と測っていない範囲は [ADR-0142](../adr/0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md) の「TST-03の実測」）**Platform 遮断時のワークロード側の挙動（TST-03、High）。ほかの確認をすべて（任意も）終えてから行う。** ワークロード → Platform の経路を遮断し、公開と `IAM` モードの応答、Pod の削除後の再起動（各クラスタは 1 ノードなので、drain の代わり）、Function の scale-from-zero、復旧後の自動回復を、時系列で記録する。完了条件は、何が何秒で止まり、何分で戻るかの記録。手順は [README](../../deploy/infra/vultr/README.md#platform-isolation-tst-03)。出典: [レビューの TODO](review-followup-implementation-todo.md) の TST-03（複数クラスタの環境が無くて保留になっていた）

### 任意（窓の最後に行う。2026-11-28、利用者の決定: 残す）

- [x] 実際の Git ホストから `application-webhook`（Platform のリリース）へ配信し、自動ビルドが始まる。レート制限が送信元の IP を数えることも確認する。出典: [application-execution](./application-execution-implementation-todo.md)「実Git hostからの実配信」（2026-11-28、GitHub App の webhook: `minerva-samples` への空のコミットの push の約 6 秒後に、`trigger=webhook` のビルドができた。レート制限は送信元の IP ごとで、手元から送り続けた 7 秒間は 326 件が通過して 28,650 件が 429、同じ時間の w1 のノードからの 24 件はすべて通った。通常の push webhook（deploy key）は、下の「見つかった問題」8 のため未確認）（2 回目の窓で、deploy key の通常の push webhook の自動ビルドを確認した）
- [ ] 別々の VM の apiserver に対する admin API のスループット（レビューの TODO の TST-05 ①）。3 台は同じ可用性ドメインなので往復時間は短く、離れた拠点の代わりにはならない。値には条件を添えて記録する（**2026-11-28、未実施。** 計測のハーネス `e2e/devcluster/kube_client_limit_bench_test.go` は Kind の開発スタックが前提で、この構成にそのまま向けられるかは準備も確認もしていない。任意の項目のために課金の窓を延ばさない、という方針と、利用者の決定「TST-03 の後、destroy」による）
- [x] GitHub App での private リポジトリのデプロイ（Application、Function、モノレポの指定）。通れば [ADR-0121](../adr/0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md) の状態を見直せる。出典: [application-execution](./application-execution-implementation-todo.md) と [function](./function-implementation-todo.md) の実機確認（w1 で Application（Dockerfile）と Function（ソース）を `minerva-samples` のサブディレクトリから。ADR-0121 の状態の見直しは Phase 6）

### この環境では対象にしないもの

| 項目 | 理由 |
|---|---|
| Pub/Sub の PROXY protocol と LB 越しの接続元 IP、Database の外部接続の接続元 IP | この構成に LB が無い。Database の外部接続（ADR-0119）は proposed で未実装 |
| etcd の容量測定、etcd のスナップショットとリストア | cloud-init は `cluster-init` もデータストアも指定していない。単一ノードの k3s の既定は SQLite で、対象の etcd が無い見込み（実機では未確認）。レビューの TODO の TST-04 ②と OPS-02 の残りも同じ。行うなら、組み込み etcd（`cluster-init`）への構成変更を別に決める |
| 50,000 Application、32GB ホストでの Function 10,000 件、1 クラスタ 1,000 Database | ノードが 16GB で、目的の規模にならない。レビューの TODO の DES-06、TST-09、TST-10 も同じ扱い |
| CNPG の HA、SeaweedFS のノード喪失、ClickHouse の 2 レプリカ | 各クラスタが 1 ノード |
| Console の目視確認など、Kind で実施できるのに未実施の項目 | OCI である必要が無い。課金の窓を延ばさず、Kind で行う |
| `deploy/examples/platform` の例だけで立てる確認（レビューの TODO の OPS-01、OPS-03） | この構成の values は、開発スタックの値と OCI の上書きで、例を使わない |
| DB バックアップの保持期間の掃除（IMP-11） | 保持は 7 日で、窓より長い |
| 実際の Slack / Discord への配信（OPS-04、G-24） | 外向きの通信なので、実際の Webhook の URL があれば Kind で確認できる |
| CI | 2026-12 まで GitHub の利用上限（Phase 2） |

## Phase 5: 3 台の起動と通し確認（課金の窓、混在構成）

### Phase 5 の記録（2026-11-28）

課金の開始は 02:54:03Z（11:54 JST）。利用者の決定: 当日中に消す。ACME は staging で起動し、Platform の安定後に本番へ切り替えた（Caddy と DNS-01 の発行者。カスタムドメイン用の `custom-domains-acme-http01` は staging のまま）。

- 起動: 3 台とも cloud-init がエラーなし。gVisor の Pod が起動。ファイアウォールは、管理者 IP から 22・6443（Platform は 80・443 も）だけが開く。ノードからメタデータは HTTP 200（隔離検査の対照）
- Platform の helmfile は Cilium の NetworkPolicy の下で通り、`iam-admin` は再起動なし（代用構成で起きたマイグレーションの拒否は起きなかった）
- メモリ（ワークロードを入れる前、各 16GB）: Platform 約 4.7GB、w1 約 2.7GB、w2 約 2.5GB
- playground（`minerva-samples`）を w1 で通した: web、worker、Job、Function、Database、Storage、Pub/Sub、Config、Workload Identity、呼び出し認証、PubSub トリガ、スケジュール。注文の作成から約 0.35 秒で Function と worker の記録がそろった。PubSub トリガの経路（8002 の私設 CA の TLS と、NATS の TLS-first）は実機で初めて通った

見つかった問題（罠の一覧の元）:

1. **同時に 2 つ目のビルドを始めると、そのビルドが永久に `Pending` になった（修正済み）。** Pod の作成がテナントのクォータ（`requests.ephemeral-storage` 20Gi）で拒否されると、Git の認証情報の Secret が残る。再試行は GitHub App のトークンが新しいので Secret を `update` するが、`build-controller` に権限が無かった。`workload-rbac` に `update` を足し（先に失敗するテスト）、w1 に適用すると止まっていたビルドが操作なしで成功した
2. **テナント NATS が、更新された証明書を読み直さない（未修正）。** 本番への切り替えで、Pod 内のファイルは新しい証明書になったが、NATS は再起動するまで古い証明書を返した。cert-manager の自動更新でも同じになる見込み（更新と期限切れは再現していない）。chart に再読み込みの仕組みが無い（→ 2026-11-28 に修正。下の修正の表）
3. Caddy の `acme_ca` の切り替えは、`reload` では反映されない（読み込み済みの staging の証明書を使い続けた）。`restart` で本番の証明書になった
4. **playground が Pub/Sub に接続できなかった（サンプル側を修正）。** `tls://nats.<domain>:4222` への INFO-first の接続は、Traefik の SNI ルーターでタイムアウトする。TLS-first は ADR-0046 の要件。`minerva-samples` のブランチ `fix/nats-tls-first` で直した（2026-11-28 に [PR #3](https://github.com/lon9/minerva-samples/pull/3) で `main` へマージ）。**`applications/pubsub` と `functions/pubsub` は同じ接続のままで、未修正。** `IssueCredentials` の応答だけでは TLS-first が要ることが分からない（→ 2026-11-28 に修正。下の修正の表）
5. 既定のテナントのクォータでは、同じ Environment の同時 2 ビルドが入らない（同時ビルド数の上限は 2）
6. CLI の `domains add --function` は、Function の名前を ID に変換しないで送るので、`function_id is malformed` になる（`--application` は名前を使える。未修正）（→ 2026-11-28 に修正。下の修正の表）
7. **workload クラスタの build-controller の通知が配信されない（未修正、影響が大きい）。** `bootstrap.sh` はクラスタごとの build-controller をサービス名 `build-<cluster>` で登録する（GitHub のトークン発行で、呼び出し元のクラスタを区別するため）。notification-worker は `<送信元の名前>.notifications.receive` で受信者を絞るので、`build-w1.notifications.receive`（存在しないキー）になり、fan-out が失敗して再試行を繰り返す。iam-authz の `CheckPermissionForPrincipals` が `UNKNOWN` を返し続け、CRITICAL の `IamServerErrors` が発火した（2026-11-28 04:50Z。確認した範囲で 170 件超）。orchestrator はサービス名を付けずにグループで登録するので対象外。Kind のマルチクラスタ構成も同じ登録をするので、同じになる見込み（未確認）（→ 2026-11-28 に修正。下の修正の表）

8. **SSH の鍵の Git の認証情報（`ssh-key`）では、clone できない（未修正）。** clone のステップは UID 1000 で動くが、`alpine/git` にはそのユーザーが無く、ssh が `No user exists for uid 1000` で終了する。w2 で見つけ、同じイメージを使って手元の amd64 でも再現した。追加した deploy key（読み取り専用）は、同じ時間内に削除した。通常の push webhook の確認で deploy key を使う手順は、この修正が要る（→ 2026-11-28 に修正。下の修正の表）
9. 1 つの GitHub App のインストールは、1 つの Project にだけ連携できる（ADR-0121 の設計どおり）。2 つ目の Project には、同じ App を使えない
10. **`audit-writer` の受け口を絞る NetworkPolicy が、構成に入っていない（未修正）。** `deploy/helm/audit-network-policies` は、helmfile にも開発用のリリース一覧にも無い。chart の送信元の既定値は `iam`・`project`・`organization` の 3 つだけで、この環境で監査を送っているほかのサービスや、ワークロードからの経路の Traefik が無いので、そのまま入れると記録が落ちる見込み（適用していない）。JWT の検証（ADR-0049）は残る（→ 2026-11-28 に修正。下の修正の表）
11. CLI の `applications update --auto-build=false` は、単独では「git のフラグには branch と URL（または認証情報）が必要」と拒否される。ヘルプは、設定を保ったまま止めると説明している（未修正）（→ 2026-11-28 に修正。下の修正の表）
12. IAM のロールを同じ名前で作ると、`AlreadyExists` ではなく `internal error` になる（一意制約の違反がそのまま返る。未修正）（→ 2026-11-28 に修正。下の修正の表）
13. GitHub App の連携を別の Project に移すには、GitHub でのアンインストールと再インストールが必要だった。`github-app` の GitCredential は、保持中のビルドが参照する間は削除できず、連携も外せないため。アンインストールの通知で、元の Project の連携は `deleted` になった

14. **OCI は、NSG のルールを削除しても確立済みの接続を切らない。** `isolate_platform` では不通を作れなかった（README と `variables.tf` の説明を直した）
15. Platform の起動中、CLI は `not authenticated; run minerva auth login` と表示した。再ログインは要らなかった。CLI は gRPC の `Unauthenticated` をすべてこの案内にする（今回の失敗の原因は追っていない。未修正）（→ 2026-11-28 に修正。下の修正の表）

修正（2026-11-28、課金の窓の後）。**この表の確認の列は修正時のもの。OCI での再確認の結果は、下の「OCI での再確認」。** Kind の確認は、本体クラスタ（Cilium）で行い、問題 7 だけ wl2 も起動した。

| 問題 | 対応 | 確認 |
|---|---|---|
| 2 | `nats-tenant` chart に `nats-server-config-reloader` のサイドカーを追加した（`tls.secretName` がある時だけ。`reloader.image` は必須） | chart のテスト。Kind の使い捨て namespace で TLS ありの 1 台を立て、証明書の Secret を差し替えると、Pod の再起動なしで 55 秒後に新しい証明書が返った。接続中のクライアントが切れないことは測っていない |
| 4 | `minerva-samples` の `applications/pubsub` と `functions/pubsub` を TLS-first にした（ブランチ `fix/pubsub-tls-first`、`2c9575d`。2026-11-28 に push して [PR #4](https://github.com/lon9/minerva-samples/pull/4) を作り、同日にマージした） | 各サンプルのテスト（サーバーに最初に送るバイト）。実環境の接続はしていない |
| 5 | 直さない（利用者の決定: 現状を仕様として記録する）。Build Pod 1 つが `requests.ephemeral-storage` を 10Gi 使い、テナントの既定の 20Gi は同じ Environment のワークロードと共有するので、2 つ目のビルドは空きができるまで待つ | なし（コードは変えていない） |
| 6 | `domains add --function` が名前を ID に変換する（`domains list` の `--function`・`--application` は ID のまま） | CLI のテスト |
| 7 | `notification-worker` は、送信元をサービスグループ優先で決める（`pkg/caller` の `ServiceIdentity` と同じ）。`build-<cluster>` のイベントは `build` になる。`notification.sourceService` の上書きは削除した。`IamAuthzService` は、未知の権限キーに `UNKNOWN` ではなく `InvalidArgument` を返す。修正前に保存されたイベント（送信元 `build-<cluster>`）は移行しない。同日の追加の修正で、IAM が `InvalidArgument` を返すイベントは再試行を打ち切るようにしたので（利用者の決定。[通知の設計書](../design/notification-service-design.md) の「fan-outの失敗の扱い」）、これらは次の処理で `failed` として記録される見込み（fan-out 用の RoleBinding が無い Project のイベントは、先に `PermissionDenied` になるので再試行が続く。Kind に残っていた古いイベントでそうなった）。打ち切りは Kind で確認した（確認用の存在しないキーのイベントは 1 回で `failed`、`build` のイベントは配信された。OCI では未確認） | テスト。Kind の wl2 の `build-controller` の `build.failed` が、送信元 `build` として通知の一覧に届いた。確認の間、`build-wl2` の fan-out の失敗と、未知の権限キーのエラーは無かった |
| 8 | `ssh-key` の clone コンテナに、step の UID を持つ `/etc/passwd` を、Pod のアノテーションから downward API でマウントする | テスト。dev の git イメージで、passwd が無い場合は同じエラー、ある場合は ssh が接続した。Kind の gVisor の Build Pod で、公開リポジトリへの ssh が、登録していない鍵の `Permission denied (publickey)` まで進んだ。登録した鍵では、Kind で private の `minerva-samples` を `ssh://` で clone し、Dockerfile のビルドが成功した（解決したコミットは `e3a0e65`。確認用の読み取り専用の deploy key は削除した。OCI では未確認）。後片付けで見つけたこと: workload クラスタ（Kind の wl2）が停止している間、Platform のレジストリの削除は、使用状況を確認できず `Unavailable` で拒否される。`build-controller` は Build の後片付けが時間切れになると finalizer を外すので、イメージのタグが残る（Kind の Project test-20261123 にリポジトリ `ssh-clone-check` とタグが残った。OCI で workload が止まった場合は未確認） |
| 10 | `audit-network-policies` の既定値を、監査を送れる全 chart と Traefik にして、helmfile と Kind のスタックの `audit-writer` の直後に入れた。dev のリリースをレンダリングして、送信元の漏れを検出するテストを足した | テスト。Kind（Cilium）で、実際の送信元の 18 Pod と Traefik は 9096 に届き、8087 は拒否。一覧に無い 3 Pod は両方拒否。適用後に IAM の監査イベントが記録された。w2 の orchestrator のイベントが届くこと自体は確認していない |
| 11 | `--auto-build` を単独で指定すると、保存済みの設定を読んで `enabled` だけを変える | CLI のテスト |
| 12 | ロール名の重複（作成と改名）は `AlreadyExists` | リポジトリのテスト（実 Postgres）。Kind の CLI でも `AlreadyExists` |
| 15 | SDK は、トークンの取得先に届かない、または 5xx・429 の場合は `Unavailable` にする。資格情報が無いか拒否された場合だけ `Unauthenticated`。**OCI で起きた表示の原因がこれかは確認していない** | SDK のテスト |

未対応: 問題 3（Caddy の `reload`。RUNBOOK の手順のまま）、9・13（ADR-0121 の設計どおり）、14（OCI の仕様）。

再確認の準備（2026-11-28、利用者の了承）: 修正を含めるため、全 35 イメージをコミット `636b24a1` からビルドし、タグ `0.1.0` を上書きして push した（Kind を停止した状態。先に `function-invoker` 1 つを push し、その後の全件は約 15 分）。35 個とも linux/amd64 と linux/arm64 があり、認証なしでは取得できない。Go の 34 個は、手元のビルド出力の両アーキテクチャのバイナリが一致した（`web-console` は対象外。push 済みイメージの中のバイナリは調べていない）。起動の確認はしていない。この時点では OCI での再確認はしていなかった（再確認は次の節）。

### OCI での再確認（2026-11-28、2 回目の窓）

構成は前回と同じ 3 台。イメージは上でビルドした `636b24a1`、CLI も同じコミットから作り直した。課金は 09:16:49Z〜10:45:43Z（約 1 時間 29 分）。`tofu` で 51 リソースを削除し、state は空。OCI の API で、インスタンスとブートボリュームは `TERMINATED` のみ、ブロックボリューム・予約 IP・VCN は 0 件。ゾーンに検証用のレコードは無い。TST-03 はやり直していない（利用者の決定）。証拠の一部は `~/.local/state/minerva/oci-mc/recheck/`（リポジトリ外）。

| 問題 | OCI で確認した結果 |
|---|---|
| 2 | ACME を staging から本番に切り替え、Certificate の status に `Issuing` を追加して更新した。Secret の変化の検知が 09:53:31Z、reloader の HUP と NATS の再読み込みが 09:54:03Z、09:54:11Z には新しいシリアルが返った。NATS の Pod は UID が同じで、再起動 0 回。接続中のクライアントが切れないことは測っていない |
| 4 | `applications/pubsub`（`main`）は w1 から publish と consume が成功した。`functions/pubsub` の `Publish` は TLS の接続はできるが、下の問題 17 で失敗する |
| 6 | `domains add --function fn-iam` が Function の ID に変換された（DNS の検証はせず、削除した） |
| 7 | w1 と w2 の `build.succeeded` が、送信元 `build` で通知の一覧に届いた。w2 のビルドの後の確認では、直近 40 分の `notification-worker` の警告とエラーは 0 件で、`IamServerErrors` も出ていない。窓の最後の確認でも、直近 75 分の警告とエラーは 0 件で、直近 90 分に発火したアラートに `IamServerErrors` は無い。fan-out の打ち切りは OCI では確認していない |
| 8 | 読み取り専用の deploy key の `ssh-key` で、private の `minerva-samples` の clone とビルドが w1（amd64）と w2（arm64）で成功した。通常の push webhook も、GitHub の配信が `202` になり、その配信の時刻にビルドができて成功した。webhook、検証用ブランチ、deploy key は削除した（webhook と deploy key は残り 0 件） |
| 10 | `default` と `storage` の Pod は、名前を引けて `kubernetes.default:443` に届く状態で、`audit-writer:9096` に届かなかった（同じ作り方の別の Pod で、8087 と `notification-worker:9097` にも届かない）。`iam`、`project`、`organization`、`application`、`build`、`release`、`registry`、`function`、`routing`、`pubsub`、`orchestrator` の記録が受け付けられた。w2 の Project の監査に、w2 の `orchestrator` の記録がある。最後の時点で、Platform の送信キューは 17 サービスすべて 0。この窓で操作していないサービスの送信は確かめていない |
| 11 | `--auto-build=false` の単独指定で、`enabled` だけが変わった |
| 12 | 同じ名前の作成と、既存の名前への改名が `role already exists` になった（改名は `--verbose` で `AlreadyExists`。メッセージには内部の接頭辞 `repo: …` が付く） |
| 15 | 代わりの操作として `hydra-public` を 0 台にして、期限切れのトークンで CLI を実行した。`not authenticated` は出ず、`deadlineexceeded: resolve credentials: … context deadline exceeded` になった（上の表の想定の `Unavailable` ではなく、時間切れ）。戻すと再ログインなしで使えた。前回の起動中の表示の原因は、今回も特定していない |

あわせて確認したもの:

- テナントの egress: w1 と w2 の Environment の `allow-egress-port-limited` にルールがある（Platform の公開 IP は 80・443・4222、各ワークロードの公開 IP は 80・443）。同じ 3 つの IP は `allow-egress-internet` の除外にある
- zot から見た送信元: ノードの `containerd` の pull と Build Pod の `crane` は、Platform の Traefik の Pod の IP。ほかに `registry-admin` の Pod の IP がある。ノードのアドレスは見えない
- Function の呼び出し認証の追加遅延（w1 のノードから自ノードの公開名、接続を使い回し、毎秒 50 件で逐次、`/?name=recheck`、同じビルドのイメージ、各 600 件を交互に 2 回。2,400 件すべて 200、トークン無しの `IAM` は 401）:

  | 対象 | p50 | p95 | p99 |
  |---|---|---|---|
  | `PUBLIC` の Function | 2.03〜2.09ms | 2.79〜2.91ms | 3.42〜5.15ms |
  | `IAM` の Function | 2.73〜2.80ms | 3.69〜3.75ms | 4.18〜4.41ms |

  追加分は p50 で約 0.6〜0.8ms、p95 で約 0.8〜0.9ms。呼び出し元とトークンは 1 つ。判定キャッシュの命中率は、この測定では取っていない。同じ閾値（p95 で 5ms 以内）を Function にも適用する（2026-11-28、利用者の決定。下の「閾値」）。

この窓で見つけた問題:

16. **最初の起動で、Platform の cloud-init が失敗した（修正済み）。** 別の apt のプロセスが `/var/lib/apt/lists/lock` を持っている間に `apt-get update` が走った（起動直後なので、イメージ自身の自動 apt と推定）。`DPkg::Lock::Timeout` を指定していても、このロックは待たれなかった。`apt-get update` を再試行するようにした（先に失敗する `tofu test`）。Platform の VM を作り直すと成功した。作り直しの起動のログにはロックの競合が無かったので、**再試行が実機で働くことは確かめていない**
17. **`functions/pubsub` の `Publish` が `502` になるが、メッセージは届く（`minerva-samples` 側。修正はマージ済み。Kind で再現と修正を確認、OCI では未確認）。** 原因はコードとログからの判断で、`bus.go` が `nats.CustomInboxPrefix("_INBOX.<公開鍵>")` を指定していないので、PubAck の購読が `Permissions Violation` になる（`applications/pubsub` は指定している）。最初の呼び出しと続けて呼んだ 5 回がすべて `502` で、5 回の分は 5 件とも届いた。呼び出し側が再試行すると重複する。直しての確認と、Kind での再現はしていない（→ 修正を [minerva-samples の PR #5](https://github.com/lon9/minerva-samples/pull/5) にした。追加したテストは、指定が無いと失敗し、あると通る。`go vet` も通る。2026-11-28 10:59Z にマージした（`dd970e8`）。この時点では、実際の NATS やデプロイした Function では確かめていない）（2026-11-28、Kind: private の `minerva-samples` の `functions/pubsub` を GitHub App の認証情報でソースからビルドし、確認用の Topic と Function で比べた（呼び出しのために `PUBLIC` にした）。修正前（`4ce80bc`）は、呼び出し 4 回がすべて `502` で、4 件とも保存され、Function のログに返信先の購読の `Permissions Violation` が出た。修正後（`dd970e8`）は 5 回すべて `200` で `sequence` が返り、保存は呼び出し 1 回につき 1 件、新しい Pod のログに権限違反は無かった。確認用のリソースは削除した。**OCI では確かめていない**）
18. **`bootstrap` 前の監査イベントが失われた可能性が高い（推定。仕様として扱い、コードは変えない。2026-11-28、利用者の決定）。** 最初の `iam-admin` の Pod は、送信キューに 56 件を残したまま `bootstrap` で入れ替わった（次の Pod の系列は 09:59:16Z から。Prometheus の最初の Pod の最後の値が 56）。キューはメモリ上にある（`pkg/auditlog`）。終了時の flush で送れたかは、Pod のログが残っていないので直接は確かめていない。`AuditEventsNotDraining` が 10:13Z に発火して 10:18Z に解消したのは、この Pod の系列が 15 分の窓に残っていたためと推定する。設定からの判断では、`bootstrap` 前の `iam-admin` は仮の Hydra クライアント ID（`bootstrap-placeholder`）で動くので、送信用のトークンを取得できず、終了時の flush を延ばしても送れない（当時のログでは確かめていない）。対象は初回の構築で、`bootstrap` が `iam-admin` を入れ替えるまでの分（[RUNBOOK](../guides/vultr-test-env-runbook.md)）
19. **ACME を staging から本番に切り替えても、発行済みの証明書は発行し直されない。** `wire.sh prereqs` の後も、テナント NATS と各ワークロードの `apps-wildcard` は staging のままだった。`Issuing` の追加で更新した（[RUNBOOK](../guides/vultr-test-env-runbook.md) に追記）

窓の後に Kind で見つけた問題（2026-11-28、問題 17 の確認中。修正済み、Kind では再確認していない）: 同じ Project で同じ名前の ServiceAccount を作ると、`AlreadyExists` ではなく `internal error` になる。`iam-admin` のログでは、一意制約 `service_accounts_project_id_name_key` の違反（`23505`）が変換されずに返っている（問題 12 はロール名だけを直した）。→ `ServiceAccountRepository` の `Create` と `CreateProvisioning` がこの制約の違反を `ErrServiceAccountAlreadyExists` にし、`iam-admin` が `AlreadyExists` を返すようにした（`TestServiceAccountRepository_returnsAlreadyExistsForATakenNameInTheProject`、`TestConnectError_takenServiceAccountNameIsAlreadyExists`、先に失敗を確認）。

想定どおりと判断したアラート: `AlertmanagerNotificationsFailing`（Webhook が仮の値）。`MeteringCollectionFailing` は pending のままで、ログには `usage has not been measured yet` があった（追っていない）。

今回の対象にしなかったもの: GitHub App（修正した問題ではない。連携し直していない）、問題 3・9・13・14（問題 5 はコードを変えていない）、TST-05、TST-03。

TST-03（Platform の不通、2026-11-28）: 詳細は [ADR-0142](../adr/0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md)。

- NSG の方式（05:59:07〜06:00:46Z）: 新しい接続は失敗し、確立済みの接続は通り続けた。`IAM` も 200 のまま
- VM の停止（不通は 06:03:43〜06:16:49Z）: `PUBLIC` は 200 のまま。`IAM` は約 6 秒で 503。イメージがノードにあれば、Pod の再起動と `PUBLIC` の Function の scale-from-zero は成功。イメージを消すと `ImagePullBackOff`
- 復旧（起動要求は 06:16:32Z）: 8002・4222 は 06:18:38Z に開き、トークンは 06:20:30Z、削除した Pod は 06:23:32Z。ワークロード側で手で直したものは無い
- 生ログは `~/.local/state/minerva/oci-mc/tst03/`（リポジトリ外。NSG の方式の分は `nsg/`）

後片付け（2026-11-28）: 06:28:58Z（15:29 JST）に `tofu` で 51 リソースを削除した。課金の窓は約 3 時間 35 分。`tofu state list` は空。OCI の API で、インスタンス 3 台は `TERMINATED`、VCN と予約 IP は 0 件、ブートボリュームは `TERMINATED`、検索でも残りは無し。ゾーンに `minerva-test` の DNS レコードは無い。

遅延（2026-11-28、w1 のノードから自ノードの公開名へ。接続を使い回し、毎秒 50 件で逐次、各約 600 件。呼び出し元とトークンは 1 つ）:

| 対象 | p50 | p95 | p99 |
|---|---|---|---|
| `PUBLIC` の Application `/healthz`（2 回） | 1.27〜1.33ms | 1.84〜2.34ms | 2.14〜4.30ms |
| `IAM` の Application `/healthz`（同じイメージ、2 回） | 2.07〜2.16ms | 2.89〜3.25ms | 3.64〜4.19ms |
| `IAM` の Function `/ping`（起動済み） | 3.01ms | 4.42ms | 7.44ms |

- `IAM` の追加分は p50 で約 0.8ms、p95 で約 1ms
- 判定キャッシュ: レート制限に当たった最初の試行の間の `workload-auth` のメトリクスで、命中 568、非命中 1。命中の平均は約 0.47ms、非命中の 1 件は約 7.5ms（うち Platform への `CheckPermission` が約 6.8ms）
- apps の入口の送信元ごとのレート制限（平均 100/秒、バースト 200）を超えると 429 になる
- **閾値（2026-11-28、利用者の決定）: `IAM` モードによる追加遅延は p95 で 5ms 以内。** 同じイメージの Application で、`IAM` と `PUBLIC` の p95 の差を比べる。今回の実測は約 1ms。5ms は実測から導いた値ではなく、余裕を持たせて決めた値。測定は w1 だけで、呼び出し元とトークンは 1 つなので、命中率は高く出やすい。判定キャッシュに当たらない場合（1 件、約 7.5ms）の性能は対象にしない。**Function にも同じ閾値を適用する（2026-11-28、利用者の決定）。** 同じビルドのイメージの Function で、`IAM` と `PUBLIC` の p95 の差を比べる。2 回目の窓の実測は w1 で約 0.8〜0.9ms（上の「OCI での再確認」）

構成: **Platform = E4（3 OCPU / 16GB）、w1 = E4（同）、w2 = A1（3 OCPU / 16GB、無料枠）**。窓の長さを決めてから始め、順序に沿って一気に進める。

- [x] `tofu plan` の内容と費用の見積りを確認し、`tofu apply`（2026-11-28 11:54 JST。51 リソース）
- [x] 3 台が起動し、DNS が引ける。k3s・Cilium が Ready。gVisor の Pod が起動する（3 台とも）（2026-11-28。amd64 の cloud-init と gVisor はこれが初確認）
- [x] `wire.sh pre-helm`（`registry-auth` を含む。ノードが `ghcr.io` から取得できることも確認）、Platform の前提部品（admission、cert-manager）、helmfile（Traefik まで）、Caddy、Console に届く
- [x] `wire.sh mtls`、workload 2 台の前提部品（admission、Knative）、workload の helmfile（controller が Ready）
- [x] `clusters[]` に `arch`（w1 = amd64、w2 = arm64）を登録（Operator API で確認）
- [x] 動作確認（計画書 §8）（子の項目はすべて完了。クラスタごとの確認の範囲は各項目の注記のとおりで、観測と PubSub トリガは w1 だけで確認した）:
  - [x] クラスタ間: workload → Platform の mTLS、Platform → workload の API、Workload Identity の交換（w1 の `IAM` モードの Function 呼び出し、Platform が w1 に作ったリソース、playground の Workload Identity）
  - [x] 配置: Project の `cluster_arch` が配置先と一致する（w2 へは w1 を `DRAINING` にして配置する）。w2 では Console と API が Buildpacks を拒否する（w1 は確認した。w2 は未確認）（w2 も一致。`DRAINING` にした w1 を避けて w2 に配置された。API は、arm64 の Buildpacks のビルドと Function のソースデプロイを拒否した。arm64 の Buildpacks のビルドは、Console の画面も利用者が確認した）
  - [x] 実行基盤: w1（amd64）と w2（arm64）の両方で、Dockerfile 経路のビルド → リリース → テナントの URL。gVisor で動く（w1 は確認した。w2 は未確認）（w2: 公開リポジトリの Dockerfile のビルドは成功したが、イメージが root で動くので、リリースは `NonRootRequired` で拒否された（想定どおり）。リリースとテナントの URL は、非 root のビルド済みイメージで確認し、gVisor の Pod は `aarch64` だった。**1 つのイメージでのビルドから URL までの通しは未確認**）（その後 w2 でも、`minerva-samples` の Dockerfile から web と worker をビルドしてリリースし、`/status` が全項目 OK、注文は worker が約 0.3 秒で処理した。通しを確認）
  - [x] Function（w2 はビルド済みイメージだけ。PubSub トリガは、8002 の私設 CA の TLS と、NATS の TLS-first をここで初めて確認する）、Database / Pub/Sub / Storage、観測。Pub/Sub は本番の ACME で確認する（staging だと `pubsub-admin` が NATS の証明書を拒否する）（w1 の Function、Database、Pub/Sub、Storage、PubSub トリガは確認した。観測と w2 は未確認）（w2: ビルド済みイメージの Function が起動し、`IAM` の呼び出しが通った。w2 のイメージは、テナントの `docker login`（CLI のトークン）で push した）（観測は w1 のログとメトリクスで確認。w2 の Database、Storage、Pub/Sub は playground の web と worker で確認した。PubSub トリガは w1 だけで確認した）
  - [x] カスタムドメイン: **サブドメインだけ**を確認する（apex は全 workload の IP を案内するので対象外）（w1 で確認）
- [x] Platform と workload の実メモリ使用量、A1 の OCPU（3 か 6）の要否を記録（2026-11-28、ワークロードを動かした状態、各 16GB: Platform 約 5.0GB、w1 約 3.3GB、w2 約 3.0GB。負荷平均は workload が 1 未満。**この確認の範囲では、A1 は 3 OCPU で足り、6 は要らなかった**）
- [x] 見つかった問題を記録（罠の一覧）（上の 1〜15。症状と対処の表は [RUNBOOK](../guides/vultr-test-env-runbook.md)）
- [x] （必須は完了。一部だけだった 2 件、クラスタをまたぐ経路の ingest / `ipBlock` と遅延の測定の Function の呼び出し認証の分は、2 回目の窓で確認した。任意の TST-05 は未実施）[他の TODO の残り](#他の-todo-の残りでこの環境で確認するもの2026-11-28-洗い出し)の必須（と、実施した任意）

## Phase 6: 片付けと運用

- [x] `tofu destroy`（Reserved IP とディスクを含む）。残りを検査（課金の止め忘れ防止）（2026-11-28 15:29 JST。上の「後片付け」）
- [ ] （**実施不可**: 2026-12-09 のアカウント停止）OCI のコスト分析で、コンパートメントごとの実費を確認し、計画書に反映（**利用者の作業**。実費の反映には時間がかかる見込みで、当日は見ていない）
- [ ] （**実施不可**: 2026-12-09 のアカウント停止）予算アラート（Phase 0 で設定）が残っていることを確認（**利用者の作業**。コンソールで確認する）
- [ ] GitHub のトークン 2 つと Cloudflare のトークンを削除し、`~/.config/minerva/ghcr-pull.token` を消して `docker logout ghcr.io` する（2026-11-28、利用者の決定: **不具合を修正して再確認するまで残す**。有効期限は再確認の予定に合わせる。`write:packages` は push の予定が無い間 `docker logout ghcr.io` してよい）（2 回目の窓の後の利用者の決定: **問題 17・18 の対応が済むまで残す**）（2026-11-28、利用者の了承で削除: `ghcr-pull.token` と `~/.config/minerva/cloudflare.token` を消し、`docker logout ghcr.io` した。**GitHub のトークン 2 つと Cloudflare のトークンの失効は未確認（利用者の作業）**）
- [ ] 検証専用の GitHub App `minerva-oci-test-d3e1c6` を削除し、`bootstrap/github-app.env` と `~/.config/minerva/github-app-oci-private-key.pem` を消す（2026-11-28、利用者の決定: **不具合を修正して再確認するまで残す**。インストールは使わない間は外してよい）（2026-11-28、利用者の了承で削除: 残っていたインストール 1 件を API で外し（残り 0 件）、`bootstrap/github-app.env` と秘密鍵を消した。**App 本体の削除は未確認（利用者の作業。GitHub の設定画面で行う）**）
- [x] `minerva-samples` に追加したもの（検証用ブランチ 2 本、webhook、deploy key）を消す（ブランチ `fix/nats-tls-first` は修正なので、消す前に `main` へ取り込むかを決める）（2026-11-28: deploy key と webhook は 0 件。今回 push したブランチは `fix/nats-tls-first` だけ。[PR #3](https://github.com/lon9/minerva-samples/pull/3) で `main` へマージした（`e3a0e65`）。push webhook の確認用の空コミット `afeebaa` は、落とさずにマージしたので `main` の履歴に残っている（ファイルの変更はない）。リモートのブランチは残っている。ほかの `feat/*` の 2 本は今回の push ではなく、触っていない）（2026-11-28、利用者の決定: **不具合を修正して再確認するまで残す**。通常の push webhook を再確認する時は、deploy key と webhook を追加し直す）（2026-11-28、利用者の了承で、`main` にマージ済みの `fix/nats-tls-first`、`fix/pubsub-tls-first`、`fix/function-pubsub-inbox-prefix` のリモートブランチを削除した。webhook と deploy key は 0 件。`feat/*` の 2 本は残した）
- [x] RUNBOOK（立てる、確認する、壊れた時、消す）と罠の一覧を `docs/` に置く（[oci-test-env-runbook.md](../guides/vultr-test-env-runbook.md)。Platform の不通で何が止まるかは [RUNBOOK](../guides/RUNBOOK.md)）
- [x] 検証結果を `docs/adr/` と計画書に反映（Buildpacks の arm64 ビルダーの有無の再調査を含む）（ADR-0121、ADR-0142、ADR-0144 と計画書 §10。**Paketo の `ubuntu-noble-builder` と `ubi-9-builder` は arm64 を含む**。ビルドは試していない。ADR-0144 は `proposed` のまま）
- [x] 「他の TODO の残り」で確認した結果を、出典の TODO に反映する（確認できた範囲と、できなかった範囲を分けて書く）（2026-11-28: 出典の7つの TODO は、確認の節に加えて元の項目にも追記し、完了を確認できた multi-cluster-helm の2項目だけチェックした。レビューの TODO は IMP-03・11・12・18・26・74 と TST-05 の各節に追記し、TST-03 は反映済み。統合ロードマップの IMP-11・12 の行も更新した。レビューの項目の状態は、この反映では変えていない（IMP-12 だけは、その後に節全体とテストを確認し、利用者の了承で `completed` にした）。ADR-0121 は実機の確認の節がある。`security-findings.md`（SEC-018）は変えていない）

## 未決事項

1. Pay As You Go への切り替え後に、Free Trial の残りのクレジットが使えるか（Phase 0）。
2. ~~クラスタの `arch` の持ち方~~ → `clusters[].arch`（2026-11-25 決定、Phase 1）。
3. Platform を arm64 にするか。ClickHouse と Valkey の実負荷は未計測。必要になってから。
4. 公開用のイメージの push の運用（タグ戦略）。
5. Project を別アーキテクチャのクラスタへ移したい要件が出た場合（B 案への移行）。
6. 検証後、deploy/infra/oci/ を本番の IaC の元として残すか。
