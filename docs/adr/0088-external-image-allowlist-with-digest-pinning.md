# ADR-0088: 外部イメージ（existingImage）は許可リスト方式とし、ダイジェストで固定する

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

`Build.spec.source.type=image`の`existingImage`は、ビルドを飛ばして既存のイメージを使う（[application-execution-design.md](../design/application-execution-design.md) 3.3章）。指定できるレジストリに制限がなく、次の問題がある。

- 外部イメージは、[ADR-0087](0087-supply-chain-scan-sbom-and-usage-signals-without-metering-service.md)のスキャン・SBOMの対象にならず、プラットフォームが内容を保証できない
- イメージのpullはkubeletが行うため、テナントのNetworkPolicy（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）では宛先を制限できない
- タグは可変で、Build作成時とPod起動時で中身が変わりうる。Releaseは不変（Rollbackで同じ状態に戻す）という前提が崩れる
- 認証が必要な外部レジストリのpull secretを扱うと、認証情報の管理範囲が大きく増える

## Decision

- 使用できるレジストリを、プラットフォーム設定`PLATFORM_ALLOWED_IMAGE_REGISTRIES`（運用者のみが変更できる。既定は自プラットフォームのレジストリのみ）の許可リストに限る。テナントは追加できない
- `existingImage`に指定されたレジストリが許可リストにない場合、`CreateBuild`は`INVALID_ARGUMENT`（reason `ImageRegistryNotAllowed`）で拒否する
- Build時に、タグをダイジェスト（`repo@sha256:...`）へ解決し、解決した値を`Build.status.imageRef`に記録する。Releaseとデプロイは、以後このダイジェストだけを参照する（タグは使わない）。ダイジェスト指定のイメージはそのまま検証する
- pull secretは扱わず、認証不要の公開イメージだけを対象にする。認証が必要な外部レジストリは、v1の対象外とする
- 許可リストの外部レジストリ由来のイメージは、スキャン・SBOM・署名検証の対象外である。この扱いはADR-0087のRisksに従う
- 自レジストリのイメージ（`existingImage`が自レジストリを指す場合）は、許可リストの検証を通り、ダイジェストへの解決を行う（Buildを経由させる統一方針は変えない）

## Alternatives Considered

### Alternative 1: 外部イメージを禁止する
- **Pros**: 最も安全で単純。スキャン・SBOMの対象を自レジストリに閉じられる
- **Cons**: 公開イメージ（汎用のworker等）を使うたびに、自レジストリへpushし直す手間がある
- **Why not**: 既定の許可リストが自レジストリのみであれば、許可を増やさない限り実質的に同じ。運用者が例外を許可できる余地を残す

### Alternative 2: 任意の公開・privateレジストリを許可し、pull secretも扱う
- **Pros**: 利用者の自由度が最大
- **Cons**: 認証情報の管理、供給元の信頼性、スキャン対象外のイメージが一気に増える
- **Why not**: 現時点では管理範囲とリスクが大きい。必要になった時点で別ADRで扱う

## Consequences

### Positive
- 既定では自レジストリのイメージしか動かず、スキャン対象外のイメージが入り込まない
- Releaseが常にダイジェストを参照するため、タグの書き換えで中身が変わらず、Rollbackの再現性が保たれる
- 許可の範囲を運用者が明示的に管理できる

### Negative
- 認証が必要な外部レジストリのイメージは使えない
- 公開イメージを使う運用者は、許可リストへの追加の手間がある
- ダイジェストへの解決のために、Build時に外部レジストリへの通信が発生する

### Risks
- 許可したレジストリのイメージ自体の安全性は、プラットフォームが保証しない。許可リストの追加は運用者の判断になる
- ダイジェストへの解決を行う主体（`build-controller`の軽いステップ）の到達性は、実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目12）。ADR-0081の既定ポリシー下で、ghcr.io・docker.ioの公開イメージのダイジェストを解決できた。**許可リストに無いレジストリ（quay.io）にも到達できた**ため、許可リストはNetworkPolicyでは強制できず、`CreateBuild`の検証と解決コードのホスト検査（リダイレクト先も検査、テナント入力を接続先にしない）で強制する。自レジストリ（クラスタ内）はプライベート範囲として遮断されるため、解決を行うPodに自レジストリ宛の許可ポリシー（`allow-egress-own-registry`）を足す
- 許可リストの変更は、既存のReleaseに影響しない（既にダイジェストで固定されている）が、以後の新しいBuildには即座に反映される

## Addendum (2026-10-06): 自レジストリのイメージはProject配下に限る

自レジストリのリポジトリ名は`<project_id>/<repo>`であり、許可リストの検証だけでは、あるProjectが別Projectのイメージを`existingImage`に指定して動かせてしまう。次を決めた。

- `existingImage`が自レジストリを指す場合、リポジトリのパスは呼び出し元の`<project_id>/`で始まらなければならない。（[ADR-0132](0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md) 7節で改訂: 他Projectのイメージは、持ち主が共有していて、digest指定のときに限り使える。）`CreateBuild`（`BUILD_ADMIN_REGISTRY_HOST`）が`INVALID_ARGUMENT`で拒否し、`build-controller`も同じ検査を繰り返す（別経路で作られたBuildでも他Projectに届かないように）。controller側の失敗は`Failed`・reason `ImageOutsideProject`
- 自レジストリのタグのダイジェスト解決は`build-controller`が行い、registry-adminのトークンエンドポイントから**そのProjectのリポジトリ1つだけのpullトークン**を取って`HEAD /v2/<repo>/manifests/<tag>`する（pushトークンと同じ資格情報）。接続先は運用者設定のホストのみで、リダイレクトは追従しない。解決はPodではなく`build-controller`内で行うため、上のRisksの`allow-egress-own-registry`は不要
- リポジトリが無い場合と、pullが許可されない場合（401/403、トークンにpullが無い）は同じ`ImageNotFound`にし、他Projectのリポジトリの有無を探れないようにする
- 開発用のTLSなしレジストリには`BUILD_CONTROLLER_REGISTRY_PLAIN_HTTP=true`（本番では使わない）
