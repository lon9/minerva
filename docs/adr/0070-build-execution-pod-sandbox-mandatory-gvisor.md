# ADR-0070: Build実行Podのサンドボックス方式はgVisor(runsc)を必須のRuntimeClassとする

**Date**: 2026-09-28
**Status**: accepted（Kanikoに関する部分は[ADR-0091](0091-buildkit-rootless-replaces-kaniko-and-env-namespaces-enforce-baseline.md)でrootless BuildKitに置き換え。gVisor必須の決定は有効）
**Deciders**: lon9, Claude

## Context

[application-execution-design.md](../design/application-execution-design.md) 10章で、push資格情報の隔離は[ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md)で解決したが、Kaniko/Buildpacksの実行Pod自体がテナントの任意コード（Dockerfileの`RUN`、buildpackのビルドスクリプト経由のnpm/pip等）を実行するリスク（ノードカーネルへの攻撃面）は未検討のまま残っていた。設計doc原案では「クラスタが対応していれば`runtimeClassName: gvisor`を既定にし、対応していないクラスタでは制限的なPodSecurity設定を代替とする」という案を挙げつつ、実装前のセキュリティレビューでの検証を要件としていた。

本ADRはその検証結果に基づき決定する。調査の結果、以下が判明した。

- **Kaniko**: gVisor(runsc)下ではコンテナランタイムの自動検出に失敗するため、`--force`フラグが必須（[kaniko#789](https://github.com/GoogleContainerTools/kaniko/issues/789)）。設定変更のみで解決する軽微な非互換
- **Buildpacks**: Paketoベースのbuildpackはすべてlibpakというライブラリでサブプロセスを実行しており、libpakは常にPTYを確保しようとする。gVisorのdevpts実装は`/dev/pts`をmode 0620でマウントするため、非root（CNB lifecycleは既定でuid 1000固定）でのPTY確保が`permission denied`で失敗し、ビルドが完走しない（[paketo-buildpacks/libpak#468](https://github.com/paketo-buildpacks/libpak/issues/468)、根本原因は[google/gvisor#14761](https://github.com/google/gvisor/issues/14761)でgVisor側の恒久修正を追跡中）。回避策として`BP_DISABLE_PTY=true`環境変数がlibpak側に実装済み（[libpak#469](https://github.com/paketo-buildpacks/libpak/pull/469)）
- gVisorのI/Oオーバーヘッドは近年大幅に改善されている。rootfs overlay（2023年にruncsの既定機能化）とdirectfsにより、ビルドのようなファイルシステム集中型ワークロードでruncとの差が約38%程度まで縮小したという報告がある（[gVisor公式ブログ](https://opensource.googleblog.com/2023/04/gvisor-improves-performance-with-root-filesystem-overlay.html)）
- K8sのRuntimeClass admissionは、Podが参照する`runtimeClassName`のRuntimeClassリソースが存在しない場合、Pod作成をadmissionで拒否する（[RuntimeClass KEP](https://github.com/kubernetes/enhancements/blob/master/keps/sig-node/585-runtime-class/README.md)）。つまり「未対応クラスタでは自動的にフォールバックする」動作にはならず、未対応クラスタでは常にPodが起動できない形になる

これらを踏まえ、設計doc原案の「対応していれば使う／対応していなければPodSecurityのみで代替する」というフォールバック方式は、検知漏れ・設定ミスにより気づかれないままサンドボックスなしで稼働し続けるリスクを持つため採用しないことにした。

## Decision

**Build実行Pod（ビルドコンテナ・pushコンテナの両方、[ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md)）に`runtimeClassName: gvisor`を必須指定する。フォールバックは設けない。**

1. Build実行を担うノードプールには、containerd + runsc（gVisor）のインストールとRuntimeClass `gvisor`の登録をクラスタの前提要件とする。既存の自前ホストインフラ（SeaweedFS、zot）と同様、一度限りの基盤セットアップコストとして許容する
2. gVisor未導入のクラスタではBuild実行PodがK8s admissionで拒否される（fail-closed）。これは意図した挙動であり、Build Serviceの前提条件をクラスタのセットアップ要件として明文化する（NetworkPolicy対応CNIが既にEnvironmentReconcilerの暗黙の前提であるのと同じ扱い）
3. gVisorに加えて、PodSecurity側でも多層防御として以下を適用する: 非root実行、全Linux capabilityのdrop、`privileged: false`、seccomp `RuntimeDefault`、CPU/メモリ/ephemeral-storageのリソース上限。gVisor単体に隔離を委ねない
4. 既知の必須ワークアラウンドを実装に組み込む:
   - Kaniko: `--force`フラグを付与する
   - Buildpacks: `BP_DISABLE_PTY=true`を既定の環境変数として全ビルドに設定する。この回避策は[google/gvisor#14761](https://github.com/google/gvisor/issues/14761)の恒久修正がリリースされた時点で不要になる可能性があるため、gVisorバージョンアップ時に見直す

## Alternatives Considered

### Alternative 1: クラスタ対応時のみgVisorを既定にし、非対応クラスタではPodSecurityのみにフォールバックする（設計doc原案）
- **Pros**: gVisor未導入のクラスタでもBuild機能自体は使える
- **Cons**: フォールバックが発生したこと自体を検知・可視化する仕組みが別途必要になる。検知漏れや設定ミスにより、運用者が気づかないままサンドボックスなしでテナントの任意コードを実行し続けるリスクがある。IAM Authzのfail-closed（[control-plane-architecture.md](../architecture/control-plane-architecture.md)）など、本プロジェクトの他の設計判断がfail-closedを一貫して選んでいることとも整合しない
- **Why not**: 「検知して初めて安全側に倒す」より「最初から要件として持たせ、満たさなければ動かない」方がシンプルで確実。RuntimeClass admissionのfail-closed特性（Contextの通り）がこの選択を自然にする

### Alternative 2: Kata Containers
- **Pros**: Podごとに軽量VMを起動するため、gVisorのユーザ空間カーネル方式よりもさらに強いハードウェア仮想化境界を持つ
- **Cons**: 専用ノードプールにネステッド仮想化（またはベアメタル）のサポートが必要で、Pod起動時間・メモリオーバーヘッドもgVisorより大きい。単一〜少数クラスタの自前ホスト運用という前提（[control-plane-architecture.md](../architecture/control-plane-architecture.md)）や、省リソース優先の技術選定基準と相性が悪い
- **Why not**: gVisorで脅威モデル（テナントの任意コード実行によるノードカーネルへの攻撃）に対して十分な隔離が得られ、運用コスト・リソース消費が小さい

### Alternative 3: サンドボックスなし、PodSecurityのみ（seccomp/非root/capability drop等）
- **Pros**: 追加のノード要件がなく実装が最速。ワークアラウンド（`--force`、`BP_DISABLE_PTY`）も不要
- **Cons**: namespace/cgroupベースの隔離はLinuxカーネル自体の脆弱性（runc/cgroups関連のCVE等）に対する防御を持たない。Build実行はテナントが完全に制御する`RUN`コマンドやビルドスクリプト（npm/pipのpostinstall等、サプライチェーン攻撃の典型的な経路）を実行するため、マルチテナントPaaSとして許容できるリスクレベルを超える
- **Why not**: 本プロダクトの脅威モデルはテナント任意コード実行を前提とするため、カーネルレベルの隔離を省くべきではない

## Consequences

### Positive
- Build実行Podのカーネル攻撃面がgVisorのユーザ空間カーネル（Sentry）によって大幅に縮小される
- フォールバックを設けないことで、「サンドボックスなしで稼働している」ことに運用者が気づかないまま放置されるリスクを構造的に排除できる（fail-closed）
- 既存の他ADR（IAM Authzのfail-closed等）と一貫した設計判断になる

### Negative
- Build実行を担う全ノード（少なくとも専用ノードプール）にcontainerd + runscのインストールとRuntimeClass登録が運用要件として追加される
- gVisor下での既知の非互換（Kanikoの`--force`、Buildpacksの`BP_DISABLE_PTY`）を実装時に組み込む必要があり、将来のgVisor/Kaniko/Buildpacksバージョンアップ時に再検証が要る
- ファイルシステムI/Oオーバーヘッドが一定残る（rootfs overlay適用後でも数十%程度）。ビルド実行時間に影響するため、実装後にベンチマークで許容範囲を確認する

### Risks
- Kanikoは2025年6月にGitHubリポジトリがアーカイブされ、今後の不具合修正や新しいgVisorバージョンへの追従が期待できなくなった（[kaniko](https://github.com/GoogleContainerTools/kaniko)）。builder選択肢としてのKaniko継続利用可否は本ADRのスコープ外だが、別途フォローアップの検討課題として残す（例: BuildKit等への切り替え検討）
- Build CRDはテナントのEnvironment Namespace（`env-<environment_id>`、3.3節）内で実行されるため、gVisorによるコンテナ境界の隔離があっても、Build Podが同一Namespace内の稼働中Application Pod/Serviceへネットワーク到達できる余地が残る可能性がある。本ADRはサンドボックス方式（カーネル境界）のみを扱い、Build Pod専用のNetworkPolicy/RBAC強化（Namespace内の水平方向の隔離）は別途の検討課題として残す
  - **解消（2026-10-24）**: Build Podは`paas.dev/build-id`ラベルを持つ（`workload-kind`は付けない。付けると使用量集計・ログ収集の対象になる）。`EnvironmentReconciler`の`allow-same-namespace`と`allow-ingress-from-traefik`は、`paas.dev/build-id`を持たないPodだけを対象（`spec.podSelector`と相手側のpeer）にする。NetworkPolicyは許可の加算なので、denyの追加ではなく許可側のselectorで除外する。Build Podに残る通信はDNS・インターネット（プライベート帯域は除外）・設定時のレジストリ・Gatewayのegressのみで（Storageへのegressも外した。Build PodにS3を使うコンテナは無い。Gatewayは残す。レジストリ（`registry.<domain>`）のルーターはTraefikの`web` entryPoint（`PLATFORM_GATEWAY_PORT`）に載り、pushがその経路を通るため。LBのアドレスはCiliumがTraefik Podに変換して評価するので、インターネットegressでは代替できない。本番相当のpushの実機通しは未確認）、同じEnvironmentの稼働中Pod（Databaseの5432を含む）には届かず、届かれもしない。検証は`services/orchestrator`の単体テストと`e2e/devcluster`の`TestTenantIsolation_RealClusterKeepsBuildPodsOutOfSameNamespaceTraffic`（kindで確認済み、2026-10-24）
- `BP_DISABLE_PTY`の要否は[google/gvisor#14761](https://github.com/google/gvisor/issues/14761)の恒久修正で将来的に不要になる可能性がある

## Related

- [ADR-0069](0069-build-push-credentials-isolated-in-separate-container.md): 本ADRが対象とするBuild実行Podのコンテナ構成
- [application-execution-design.md](../design/application-execution-design.md) 10章: 本ADRが解決する未決事項の出所
