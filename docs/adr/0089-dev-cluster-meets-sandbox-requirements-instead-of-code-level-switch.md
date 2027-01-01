# ADR-0089: 開発環境はクラスタ側を要件に合わせ、コード側にサンドボックスの無効化スイッチを設けない

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

Build・実行PodはいずれもgVisor（`runtimeClassName`）を必須とし、未導入のクラスタではadmissionがPod作成を拒否する（fail-closed、[ADR-0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md)、[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。NetworkPolicyの強制も、本番CNI（Cilium）を前提にしている。

ローカル開発（WSL2 + Docker Desktop）には、次の制約がある。

- 現在のローカル構成（Procfile・docker-compose）にはK8sクラスタがなく、Orchestrator・build-controller・Job等のreconcilerの動作確認には、クラスタが初めて必要になる
- WSL2のDockerは、セッションによって使えなくなることがある（AGENTS.mdの「Docker/WSL2の注意」）
- gVisorとNetworkPolicyの強制が、WSL2上のクラスタで動くかは未検証である
- devのために本番のfail-closedを弱めるスイッチをコードに入れると、本番の設定ミスでサンドボックスなしにテナントのコードが動く経路（fail-open）が生まれる。ADR-0070がフォールバックを退けた理由と同じである

## Decision

**コードにサンドボックスの無効化スイッチを設けない。開発クラスタの側を、本番と同じ要件に合わせる。**

1. **開発クラスタ**: `deploy/dev/cluster/`に、kindによるクラスタの構築・削除スクリプトを置く。CNIはCilium（本番と同じ、バージョンを固定）、ノードにrunsc（gVisor）とRuntimeClass `gvisor`を導入する。本番と同じadmissionポリシー（ADR-0070/0081）とPSS・NetworkPolicyを適用し、コード側の分岐は作らない。`make dev-cluster-up`/`dev-cluster-down`で操作し、通常の開発プロセス（`DEV_PROCS`）には含めない（必要なときだけ起動する、省リソース）
2. **reconcilerのテスト**: リソース生成・status写像・不変検証（CEL）は、envtest（kube-apiserverとetcdのみ、Podは動かない）で行う。日常のテストは、Docker・クラスタなしで回る
3. **実Podを動かす検証**: 隔離の実挙動（gVisor下のBuild、NetworkPolicyの強制、Quota超過）は、開発クラスタまたはステージングでのみ確認する。クラスタを要するテストは`e2e/`配下の専用パッケージに置き、開発クラスタが未起動なら明示的にスキップする（起動条件は環境変数で判定し、静かに成功扱いにはしない）
4. **代替のスイッチ（条件付き）**: 開発クラスタでrunscまたはNetworkPolicyの強制がWSL2で動かないとスパイク（未決事項8番）で確認された場合に限り、明示的なopt-inスイッチを別ADRで追加する。その場合の最低条件は、未設定なら起動失敗（既定は必須）、無効時はメトリクスとEnvironmentのconditionで可視化、本番のadmissionポリシーは変更しない、とする。本ADRでは決めない

## Alternatives Considered

### Alternative 1: コード側に`SANDBOX_MODE=required|disabled`を今すぐ入れる
- **Pros**: 実装が最も簡単で、WSL2でもreconcilerを動かせる
- **Cons**: 本番の設定ミスによるfail-openの経路ができる。ADR-0070が避けた形になる
- **Why not**: 開発の便利さのために本番の安全性の前提を弱めない。必要性がスパイクで確認されてから、条件付きで追加する

### Alternative 2: envtestのみで開発し、開発クラスタを作らない
- **Pros**: 最も軽く、Dockerが不安定でも動く。追加の構築物が不要
- **Cons**: 隔離・NetworkPolicy・Quotaの実行時の挙動を、ローカルで確認できない。問題の発見がステージング以降に遅れる
- **Why not**: envtestは日常のテストに使うが、隔離の実挙動を確認する手段も必要なため、併用にする

## Consequences

### Positive
- 本番のfail-closedが弱まらず、開発と本番で同じコード・ポリシーが動く
- 日常のテストはenvtestで軽く回り、クラスタは必要なときだけ起動する
- CNIが本番と同じCiliumのため、NetworkPolicyの挙動の差が小さい

### Negative
- 開発クラスタの構築・維持のコスト（スクリプト、バージョン固定、メモリ・ディスク）がかかる
- WSL2でrunscが動かない場合、開発クラスタでの実Pod検証の範囲が限られる
- クラスタを要するテストが、環境によってスキップされる

### Risks
- runsc・Ciliumのkind上での動作、WSL2のカーネルとの相性は未検証で、スパイク（未決事項8番）の項目に加える。動かない場合は上記4.の別ADRに進む
- 開発クラスタのバージョンが本番から乖離すると、開発で見つからない不具合が出る。Cilium・gVisor・K8sのバージョンを`deploy/`の設定で一元管理し、本番と同じ値を参照する
- WSL2のDocker不安定（AGENTS.md）で、開発クラスタのテストが断続的に失敗する可能性がある。その場合はスキップとして扱い、成功扱いにしない
