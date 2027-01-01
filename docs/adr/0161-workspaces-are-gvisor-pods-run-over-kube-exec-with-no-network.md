# ADR-0161: エージェントの作業場所は、通信を既定で全て止めたgVisorのPodとし、Kubernetesのexecで操作する

**Date**: 2026-12-13
**Status**: accepted
**Deciders**: lon9, Claude

## Context

エージェントが検証のためにコマンドを実行し、ファイルを出し入れする場所が無い。今は1回ずつのJobの実行だけである（[設計書](../design/agent-platform-design.md) 5章）。これは、エージェントがProjectの中で任意のコードを実行できるようにするため、[ADR-0155](0155-agents-are-primary-users-of-tenant-services.md)の決定5（権限を広げる機能は、既定を狭くする）の対象である。

2026-12-13にKindで確かめた（[スパイク結果](../spikes/agent-workspace-spike-results.md)）。gVisorのPodで、Kubernetesのexecによる実行と転送は動き、port-forwardは使えない。クライアントを中断しても中のコマンドは動き続ける。CiliumのFQDN指定は、同じCDNの別のホストへの通信を塞ぎきれない。

## Decision

リポジトリ所有者の決定（2026-12-13）は次のとおり。

1. **実行とファイル転送はKubernetesのexecで行う。** Podの中にサーバーを置かない。
2. **通信は既定で全て止め、作るときに選んだ作業場所だけ、インターネットへの外向きを許可する。** 既定（`NONE`）はDNSも含めて止め、CiliumNetworkPolicyの拒否ルール（`egressDeny`）を使う。`INTERNET`で開くのは公開インターネットとDNSだけである。内向きはどちらも拒否する。後から切り替えられない。
3. **APIは新しいサービス`workspace`に置く。** `workspace-admin`（Platform）はPostgresを持たず、認可、クォータ、`Workspace` CRDの読み書き、execを担う。
4. **Podはorchestratorの`WorkspaceReconciler`が作る。** agent-sandboxは採用しない。将来移る可能性はある。
5. **v1はファイルを残さない。** 停止と再開は持たない。
6. **イメージは、プラットフォームが用意する固定の一覧と、そのProjectのRegistryのイメージを許可する。** 他のProjectが共有したイメージ（ADR-0132）はv1では使えない。
7. **監査には、実行したコマンドの行を記録する。** 出力は記録しない。
8. **期限と大きさの初期値**は[workspace-design.md](../design/workspace-design.md) 8章のとおりにする。

形と置き方の詳細は[workspace-design.md](../design/workspace-design.md)にある。

## 権限を広げる点（ADR-0155の決定5）

- **何が開くか。** 権限を持つ主体（人とエージェント）が、Environmentの中で任意のコマンドを実行できる。`INTERNET`の作業場所では、そのコマンドが公開インターネットの任意の宛先と通信できる。
- **安全に使える条件。**
  - gVisor（[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）。非root、capabilityなし
  - ServiceAccountトークン、Workload Identity、Secret、Configを渡さない
  - 通信は既定で全て止める。必要なポリシーがNamespaceに無い間はPodを作らない
  - `INTERNET`で作るには、作成とは別の権限キーが要る。プライベートアドレス、リンクローカル（クラウドのメタデータ）、クラスタ内、`PLATFORM_EGRESS_DENY_CIDRS`へは開かない
  - 期限を必須にし、上限を持つ。EnvironmentのQuotaに数える
  - 専用の権限キーを設け、writerに自動では含めない
  - `workspace-admin`の`pods/exec`は、admission policyで`env-*`の`ws-`で始まるPodに限る
  - execの制限は名前で、通信の拒否はラベルで選ぶため、admission policyで両者を結ぶ。`env-*`の`ws-`で始まるPodは、orchestratorだけが作れ、作業場所のラベルを必須にし、後から外せない
- **自分のProjectのイメージで開くもの。** そのProjectのRegistryにpushできる主体が、作業場所で動くプログラムを用意できる。作った人と別の人がそのイメージを選んで実行する場合もある。隔離と通信の制限は固定のイメージと同じである。
- **コマンド行の記録で残るもの。** 引数に書いた秘密は、監査の保存期間のあいだ残り、監査を読める主体に見える。秘密は引数でなくファイルで渡すよう、MCPのツールの説明に書く。
- **あわせて広がる権限。** orchestratorは今、Podを直接は作れない。`env-*`の`ws-`で始まるPodの作成と削除を足す（admission policyで限る）
- **残るリスク（`INTERNET`）。** 作業場所に渡したファイルを外へ送れる。取得した内容に悪意ある指示が混ざる。minervaの公開IPが不正な通信に使われる。minervaの公開エンドポイントが公開インターネットにあれば、外部と同じように届く（資格情報は持たない）。これは今のJobとApplicationが持つ外向き通信（ADR-0081の`allow-egress-internet`）と同じ範囲である。
- **権限キーは人の承認を保証しない。** MCPからロールを付けられる主体は、自分に付けられる。IAMの権限付与をエージェントにどこまで許すかは未決定である。
- **通信を止めることで防げる範囲。** デプロイやJobの権限を持つ主体は、そちらで外と通信できる。拒否が効くのは、作業場所の権限だけを持つ主体に対してである。
- **最も安全な代替。** 対話的な実行を持たず、今のJobの実行を使い、待ちと出力の取得だけを足す。同じ環境で続けて実行できず、コマンドを変えるたびにJobの更新が要る。

### execの制限で確かめたこと

`pods/exec`はRBACでは対象のPodを絞れない。ValidatingAdmissionPolicyは`CONNECT`で拒否できるが、`object`は`PodExecOptions`で、**Podのラベルは見えない**。条件に使えるのはNamespaceとPodの名前である（2026-12-13、Kindで確認）。このため作業場所のIDとPod名は`ws-`で始め、この接頭辞を他のリソースに使わない。

## Alternatives Considered

### Alternative 1: agent-sandboxを使う
- **Pros**: 停止と再開、期限、ウォームプールがある。SIG Appsのサブプロジェクトである。
- **Cons**: ワークロードクラスタごとにコントローラ（約47MB）が増える。APIは`v1beta1`。execは持たない。全Namespaceを操作する第三者のコントローラが加わる。ウォームプールはNamespaceをまたげず、Environmentごとに待機Podが要る。
- **Why not**: v1は停止と再開を持たず、ウォームプールも使わないため、残る利点が期限だけである。

### Alternative 2: Pod内のサーバー（`sandboxd`）で実行する
- **Pros**: `pods/exec`の権限が要らない。
- **Cons**: 認証もTLSも無く、NetworkPolicyだけが境界になる。内向きを全て止められない。
- **Why not**: 通信を全て止める決定と両立しない。

### Alternative 3: 拒否ルールを使わず、許可ポリシーからの除外だけで止める
- **Pros**: 標準の`networking.k8s.io/v1`だけで作れる（ADR-0081の方針）。
- **Cons**: Environmentには全Podを対象にする許可がある。除外を1つ忘れると通信が開く。
- **Why not**: 既定の作業場所は、拒否ルールで二重に閉じる。`INTERNET`を成り立たせるために除外も使う。

### Alternative 4: 宛先を絞って許可する（FQDN指定、ミラー、中継）
- **Pros**: 依存パッケージの取得などに必要な宛先だけを開ける。
- **Cons**: FQDN指定は塞ぎきれない。ミラーと中継は常駐が増え、中継は独自CAも要る。
- **Why not**: 宛先を絞る必要はまだ確かめられていない。出てきたら別のADRで足す。

### Alternative 5: Applicationサービスに足す
- **Pros**: 常駐が増えない。
- **Cons**: 外部のwebhookを受ける部品に`pods/exec`が加わる。
- **Why not**: 強い権限は小さいプロセスに閉じ込める。

### Alternative 6: 通信は常に全て止める
- **Pros**: 最も狭い。
- **Cons**: 依存パッケージの取得、外部APIを呼ぶテスト、データの取得ができない。
- **Why not**: 必要になる可能性が高い（リポジトリ所有者の判断、2026-12-13）。

## Consequences

### Positive
- エージェントが、同じ環境で続けてコマンドを実行できる
- 既定の作業場所は、中のコードが外へ持ち出す経路と、他のリソースへ到達する経路が無い

### Negative
- 既定の作業場所からは、依存パッケージもリポジトリも取得できない。必要なら`INTERNET`で作る
- Environmentの全ての許可ポリシーが、作業場所のPodを除外する必要がある（orchestratorの変更）。除外を忘れると`INTERNET`の作業場所がクラスタ内へ開くため、テストで全ポリシーを確かめる
- 常駐するプロセス（`workspace-admin`）が1つ増える
- Cilium固有の機能に頼る（ADR-0081の「標準APIを基礎にする」の例外。Functionの内部URLのL7ポリシーに次ぐ）

### Risks
- **マルチクラスタでのexec**（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）は、2台のKindの間では動いた。実環境のクラスタ間の経路は確かめていない
- 拒否のポリシーは、先に置いてあればPodの起動直後から効き、後から足しても約1秒で効いた（Kind）。`INTERNET`の組み合わせも期待どおりだった（[スパイク結果](../spikes/agent-workspace-spike-results.md)）
- execの標準入力は、runcのPodで欠けても成功になることがあった。gVisorでは欠けなかったが、書き込みは照合する
- CiliumでないCNIでは拒否が効かない。CiliumNetworkPolicyを作れないクラスタでは、作業場所を作らない
- agent-sandboxへ移る場合に備え、公開するAPIにPodやCRDの形を出さない

## 決めていないこと

- 監査の記録の保存期間を、作業の記録について別にするか（[設計書](../design/agent-platform-design.md) 10章）
- プラットフォームが用意する固定のイメージの中身
