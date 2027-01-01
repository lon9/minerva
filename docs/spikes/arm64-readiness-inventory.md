# arm64 対応の棚卸し

OCI の Arm（Ampere A1）をクラウド検証環境に使えるかの前提調査（zot の固定と Buildpacks の扱いは 2026-11-25 に対応した。[統合 TODO](../todo/multicluster-cloud-test-env-implementation-todo.md) の Phase 1）で、以下は対応前の状態（[multicluster-cloud-test-plan.md](../design/multicluster-cloud-test-plan.md) の事業者比較用）。2026-11-24 時点。

方法: `docker buildx imagetools inspect` で各イメージのマニフェストに `linux/arm64` があるかを実測した。ローカルで実行した結果で、実クラスタでの起動は未確認。

## 結論

- サードパーティのイメージは **ほぼ全て arm64 対応済み**。止まるのは次の 3 点。
  1. **Buildpacks のビルダーイメージが amd64 のみ**（Paketo と Google の 2 つ。実測）。アプリのビルドは Buildpacks 経路が使えない。
  2. **zot が `zot-linux-amd64` に固定**されている（`deploy/dev/cluster/versions.env`、`stack-values/zot.yaml`、`deploy/helm/zot/chart_test.go`）。`ghcr.io/project-zot/zot:v2.1.21` には arm64 がある。
  3. **自前イメージを amd64 で作っている**。`mk/image.mk` の `go build` は `GOARCH` 未指定でビルドホストのアーキテクチャに従い、`docker build` も単一アーキテクチャ。`IMAGE_SERVICES`（約 33 サービス）と web-console、registry-s3-credentials が対象。
- さらにコード側に `runImagePlatform = "linux/amd64"`（`services/build/build_pod.go:61`）の固定がある。

## 1. 要対応

| 対象 | 現状 | 対応案 |
|---|---|---|
| Buildpacks ビルダー: `paketobuildpacks/builder-jammy-base`、`gcr.io/buildpacks/builder:google-24` | 単一マニフェストで amd64 のみ。`build-controller.yaml` で digest 固定 | arm64 のビルダーが存在するか調べる。無ければ arm64 ノードでは Dockerfile 経路（BuildKit）だけにする、または Buildpacks のビルドだけ amd64 ノードに置く |
| 同、run イメージ `gcr.io/buildpacks/google-24/run` | amd64 のみ（`paketobuildpacks/run-jammy-base` は arm64 あり） | 同上 |
| `runImagePlatform = "linux/amd64"`（`build_pod.go:61`、`build_containers.go:86`） | crane の pull を amd64 に固定。テスト 2 か所（`build_pod_test.go:345,760`）と `scripts/spike/faas/s5-build.sh:43` も同じ | ノードのアーキテクチャから決める（設定値にする）。run イメージとビルダーの組が一致している必要がある |
| zot: `zot-linux-amd64:v2.1.21` | アーキテクチャ名入りのイメージ名で固定 | `ghcr.io/project-zot/zot:v2.1.21`（マルチアーキ）に変える。3 か所とテストを更新 |
| 自前の Go イメージ（約 33 サービス、`mk/image.mk`） | ビルドホストのアーキテクチャのみ | `GOARCH` を指定し、`docker buildx build --platform linux/amd64,linux/arm64` でマニフェストを作る。ベースの `distroless/static-debian12:nonroot` と `scratch` は arm64 対応済み |
| web-console / operator-console | `node:26-alpine` と `nginx` を使う。どちらも arm64 あり | buildx で両アーキテクチャを作る（静的ファイルなので差は出ない） |
| `ghcr.io/minerva/function-invoker:0.1.0` | 自前。上と同じ | 同上 |
| CI | `.github/workflows/ci.yml` にイメージのビルド・push の工程が無い（`release.yml` は CLI のみで arm64 も作っている） | イメージの buildx 工程を足すのは別タスク |

## 2. 対応済み（実測で `linux/arm64` あり）

| 区分 | イメージ |
|---|---|
| ノード | `rancher/k3s:v1.37.0-k3s1` |
| CNI・基盤 | `quay.io/cilium/cilium:v1.20.2`、`cilium/operator-generic:v1.20.2`、cert-manager-controller `v1.21.3`、`traefik:v3.7.0`、Flagger `1.45.0` |
| Knative | serving controller `v1.23.0`（`serving-core.yaml` は GitHub Releases から取得） |
| DB・メッセージ | CNPG operator `1.30.1`、plugin-barman-cloud `v0.15.1`、`ghcr.io/cloudnative-pg/postgresql:18`、`valkey/valkey:9`、`nats:2.15`、`clickhouse/clickhouse-server:26.9` |
| 観測 | `prom/prometheus:v3.14.0`、`prom/alertmanager:v0.28.0`、`jaegertracing/jaeger:2.1.0`、`otel/opentelemetry-collector-contrib:0.120.0`、`victoriametrics/victoria-logs:v1.53.0`、fluent-bit `5.1.5`、kube-state-metrics `v2.20.0` |
| 認証 | `oryd/hydra:v2.3.0` |
| ビルド | `moby/buildkit:v0.23.2-rootless`、`alpine/git:2.45.2`、`crane:debug`（いずれも digest 固定のものがマルチアーキの index を指すことを確認） |
| その他 | `chrislusf/seaweedfs`、`rclone/rclone`、`registry.k8s.io/etcd:3.5.16-0`、`busybox:1.37`、Caddy |

注: 一部は調査時のタグ（`latest` など）で確認した。本番値の固定タグは `MINERVA_VALUES_DIR`（git 管理外）側にあるので、そのタグでも再確認する。

## 3. 未確認

- **gVisor（`runsc`）**: `up.sh` と旧 Hetzner の cloud-init は `$(uname -m)` でパスを組むので、`aarch64` の配布物が同じ形で置かれていれば動く。ただし `GVISOR_RELEASE=20260921.0` の URL がこの環境では x86_64・aarch64 とも 404 で、**実在を確認できていない**。実際にダウンロードできる環境で再確認する。→ 2026-11-25 に `gvisor.tar.bz2`（と `.sha512`）が x86_64・aarch64 とも HTTP 200 であることを確認した（個別ファイル `runsc` などの URL は 404）。起動は未確認。
- **gVisor + k3s containerd の設定**（`config-v3.toml.tmpl`）は amd64 でも未検証（計画書 §5.1）。arm64 で差が出るかは起動して見るしかない。
- **ClickHouse の arm64 の実負荷**、Knative のネットワーク層なし構成での動作。
- **Go 側の依存**: 純 Go（`CGO_ENABLED=0`）でビルドしているので cgo 由来の問題は無い見込みだが、クロスビルドを通して確認していない。
- **テナントアプリの run イメージ**: ビルダーが arm64 になった場合、テナントのアプリは arm64 で動く。本番が amd64 なら、検証環境と本番の差になる。

## 4. 作業の順序（arm64 を採る場合）

1. zot のイメージ名をマルチアーキに変える（小さく、amd64 でも害が無い）。
2. `runImagePlatform` を設定値にする（既定は amd64、TDD で `build_pod_test.go` を更新）。
3. `mk/image.mk` に `--platform` 指定のマルチアーキビルドを足し、1 サービスで arm64 イメージを Kind（arm64 ノード）で動かして確認する。
4. Buildpacks のビルダーの arm64 有無を調べ、無ければ arm64 ノードでの Buildpacks を対象外にする。
5. gVisor の aarch64 配布物を取得して確認する。
6. その後に事業者（OCI）の費用・在庫・アカウントの比較に戻る。
