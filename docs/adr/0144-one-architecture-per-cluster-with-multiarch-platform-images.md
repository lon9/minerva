# ADR-0144: arm64対応は1クラスタ=1アーキテクチャとし、自前イメージだけをマルチアーキにする

**Date**: 2026-11-25
**Status**: accepted
**Deciders**: lon9

> 検証環境の計画は `docs/design/multicluster-cloud-test-plan.md`、作業は `docs/todo/multicluster-cloud-test-env-implementation-todo.md`、現状の調査は `docs/todo/arm64-readiness-inventory.md`。

## Context

OCIの検証環境では、費用を抑えるためにワークロードクラスタの1台をArm（`VM.Standard.A1.Flex`）にする。サードパーティのイメージはほぼarm64に対応しているが、自前イメージはamd64だけで作っており、build-controllerはrunイメージの取得を `linux/amd64` に固定している。Buildpacksのビルダー（PaketoとGoogleの2つ）はamd64のみだった（2026-11-24にマニフェストを確認）。

## Decision

1. **1クラスタ = 1アーキテクチャとする。** クラスタの設定（`clusters[].arch`、必須）に `arch` を持たせ、`Project` と `Environment` は出力専用の `cluster_arch` を返す。配置（fill-first）は `arch` を条件にしない。Projectは作成時にクラスタが決まるので、そのクラスタの `arch` がProjectの `arch` になる。そのクラスタのビルダーとrunイメージは同じアーキテクチャに揃える。Projectを別のクラスタへ移せるのは、同じアーキテクチャの間に限る。クラスタごとに別のアーキテクチャを持つことは許す。テナントのアプリはマルチアーキでビルドしない。
2. **自前イメージはマルチアーキのマニフェストリスト（1つのタグ）にする。** GoはホストでGOARCHを指定してクロスコンパイルし、GoのイメージのDockerfileは `COPY` だけにする。ConsoleのイメージのnodeステージはビルドホストのアーキテクチャでRUNする（`--platform=$BUILDPLATFORM`）。QEMUはビルドに使わない。
3. **Buildpacksはamd64クラスタだけで使う。** arm64クラスタのビルドはDockerfile経路（BuildKit）だけにする。arm64クラスタではBuildpacksを選べないようにする。Consoleは選択肢を出さず、APIは `INVALID_ARGUMENT` で拒否し、自動ビルドの空のbuilderは `buildkit` にする。build-controllerも拒否する。**ソースからのFunctionのデプロイはBuildpacksを使うので、arm64クラスタではビルド済みイメージだけになる。**
4. **CIが毎回見るのはクロスビルドと静的検査（マニフェストとELFヘッダ）だけにする。** arm64の起動確認とKindは手動（`workflow_dispatch`）とローカルで行い、通し確認は実機で行う。
5. **検証環境は最初から混在構成にする。** Platform = amd64、w1 = amd64、w2 = arm64 の3台を1回の課金の窓で立て、全台amd64の段階は挟まない。課金の前に、無料枠のArm 1台でcloud-initとarm64の問題を確認する。

## Alternatives Considered

### Alternative 1: テナントのアプリもマルチアーキでビルドする
- **Pros**: Projectをアーキテクチャに関係なく移動・配置できる。
- **Cons**: ビルドの時間と保存容量が増える。クロスビルドできない言語やDockerfileがある。Buildpacksのarm64ビルダーが要る。
- **Why not**: 別アーキテクチャへ移す要件がまだ無い。要件が出た時に足す。

### Alternative 2: 検証環境を全台amd64にする
- **Pros**: arm64対応が要らない。Buildpacksも全クラスタで使える。
- **Cons**: 課金されるVMが2台から3台に増える。arm64の問題が見つからない。
- **Why not**: 費用を最小にする方針に合わない。

### Alternative 3: 全台arm64にする
- **Pros**: アーキテクチャが1つで済む。
- **Cons**: Buildpacks経路を一度も確認できない。PlatformのClickHouseとValkeyのarm64での実負荷は未計測。
- **Why not**: 混在構成ならArm 1台で両方のアーキテクチャを確認できる。

### Alternative 4: CIで毎回arm64の起動とKindまで確認する
- **Pros**: arm64だけで起きる問題を早く見つける。
- **Cons**: CIの時間と使用分数が増える。
- **Why not**: 自前のGoバイナリは `CGO_ENABLED=0` で、クロスビルドと静的検査で大半を確認できる見込み（未確認）。arm64ランナーは `workflow_dispatch` で使える。

## Consequences

### Positive
- Arm 1台で、amd64とarm64の両方を1つの検証環境で確認できる。
- 1つのタグで両アーキテクチャに配れるので、イメージのタグをクラスタごとに分けなくてよい。

### Negative
- 利用者はProjectのアーキテクチャを選べない。特定のアーキテクチャに配置するには、運用者が他のクラスタを `DRAINING` にする。
- arm64クラスタではBuildpacksのビルドと、ソースからのFunctionのデプロイができない。
- テナントのアプリはarm64クラスタではarm64で動く。本番がamd64だけなら、検証と本番に差が出る。

### Risks
- `clusters[].arch` は設定値で、ノードの実際のアーキテクチャとは照合しない。build-controllerの `BUILD_CONTROLLER_ARCH` も別の設定で、食い違うと画面とAPIの判定とビルドの結果がずれる。
- gVisorのaarch64配布物のtarballは実在する(2026-11-25に確認)が、起動は確認していない。無料枠のArm 1台で最初に確認し、使えなければこの決定を見直す。
- arm64だけで起きる実行時の問題はCIで見つからない。手動の起動確認と実機の通し確認で補う。

## 実機の確認（2026-11-28、OCI）

Platform = E4、w1 = E4、w2 = A1（3 OCPU / 16GB）の混在構成で確認した。**状態は `proposed` のまま**（変える判断はしていない）。

- w2（arm64）に配置したProjectの `cluster_arch` が一致した。APIはBuildpacksのビルドと、ソースからのFunctionのデプロイを拒否した。arm64のBuildpacksのビルドは、Consoleの画面も利用者が確認した。
- w2で、DockerfileのビルドからリリースとテナントのURLまで通った（`minerva-samples` のwebとworker）。gVisorのPodは `aarch64`。ビルド済みイメージのFunction、Database、Storage、Pub/Sub、テナントの隔離検査（31項目、2回）も通った。w2のPubSubトリガは確認していない。
- A1の3 OCPUで、この確認の範囲では足りた。

### Buildpacksのビルダーの再調査（2026-11-28、`docker buildx imagetools inspect` のマニフェスト）

| イメージ | アーキテクチャ |
|---|---|
| `paketobuildpacks/builder-jammy-base:latest`（開発用の設定はdigest固定で同じ系列） | 単一マニフェスト |
| `paketobuildpacks/run-jammy-base:latest` | amd64、arm64 |
| `gcr.io/buildpacks/builder:google-24` と `google-24/run:latest`（Function用） | 単一マニフェスト |
| `paketobuildpacks/ubuntu-noble-builder:latest` | amd64、arm64 |
| `paketobuildpacks/ubi-9-builder:latest` | amd64、arm64 |

今使っているビルダーには、arm64を含むマニフェストが無い（単一マニフェストのイメージの中身は今回開いていない。2026-11-24の確認ではamd64）。**Paketoには、arm64を含むマニフェストを持つ別のビルダーがある。** 含まれる言語のbuildpackがarm64で動くか、このビルド経路で使えるかは試していない。Function用のGoogleのビルダーの代わりは調べていない。決定の3は変えない。見直すときは、`ubuntu-noble-builder` をarm64で試すことが起点になる。

## 混在構成の検証の中断（2026-12-09）

OCIのアカウントが停止され、検証環境はVultrに移った（[Vultr版TODO](../todo/vultr-multicluster-test-env-implementation-todo.md)）。Vultrにはarm64のプランが無いので、Decision 5の混在構成はVultrでは確認できない。上の「実機の確認（2026-11-28、OCI）」以降、arm64の確認（ghcr.ioのarm64のpull、arm64でのBuildpacksの拒否、混在クラスタの配置、arm64のgVisor）は、arm64を使える事業者が見つかるまで未検証のまま残す。決定は変えない。
