# エージェントの作業場所 スパイク結果（2026-12-13）

[agent-platform-design.md](../design/agent-platform-design.md) 5章と8.2の確認。再現手順は[scripts/spike/agent-workspace/](../../scripts/spike/agent-workspace/README.md)。

## 条件

- Kind（`minerva-dev`、control-planeとworkerの2台、WSL2）。Kubernetes v1.37.0、Cilium 1.20.2、gVisor 20260921.0
- [agent-sandbox](https://github.com/kubernetes-sigs/agent-sandbox) v1.0.14（2026-12-10公開）の`sandbox-with-extensions.yaml`
- 作業場所は`env-`で始まるNamespaceに置き、テナント向けのadmission policy（gVisor必須、restrictedの項目）がかかる状態で、`python:3.13-slim`を非rootで動かした。イメージは両ノードに取得済み
- このNamespaceは手で作った。minervaのEnvironmentに入るNetworkPolicy（ADR-0081）は無いので、下の「ポリシーなし」はテナントの既定の状態ではない
- 各項目は1回の実行。時間は`kubectl`を含む壁時計の値で、`kubectl`の2回分は約0.36秒（中央値）

## 結果

### agent-sandbox

- APIは`agents.x-k8s.io/v1beta1`と`extensions.agents.x-k8s.io/v1beta1`。リリース番号は1.0系だが、APIはbetaである。2026-10以降はほぼ週次で公開されている
- コントローラは1レプリカで、Podのメモリは約47MB（うちanon約26MB）。マニフェストにリソースの指定は無い
- `Sandbox`は`operatingMode`（`Running`／`Suspended`）と`shutdownTime`／`shutdownPolicy`を持つ
- コントローラが作るPodは、上のadmission policyを通った
- **execのAPIは持たない。** 実行とファイル操作は、Kubernetesのexecか、イメージに入れるサーバー（`sandboxd`。gRPCとREST）で行う。`sandboxd`は認証もTLSもせず、到達の制限はNetworkPolicyなどに任せる（[KEP-539.2](https://github.com/kubernetes-sigs/agent-sandbox/blob/v1.0.14/docs/keps/539.2-runtime-standardization/README.md)。読んだだけで、動かしていない）
- `SandboxTemplate`の既定（`networkPolicyManagement: Managed`）が作るNetworkPolicyは、**プライベートアドレスとリンクローカル以外への外向き通信をすべて許可する**。設計の「既定で拒否」には`Unmanaged`にして自分でポリシーを持つ必要がある

### 起動と停止

| 操作 | 時間 |
|---|---|
| `Sandbox`の作成からReady（10回） | 中央値1.00秒（0.96〜1.31秒） |
| ウォームプール（3台）からのclaim（10回） | 中央値0.52秒（0.49〜0.60秒） |
| 1GiのPVC付きの作成（local-path、1回） | 6.7秒 |
| 停止（`Suspended`。Podが消える） | 1.0秒 |
| 再開（execが通るまで） | 2.0秒 |

- 停止中もPVCは残る。再開後、PVCのファイルは残り、それ以外（`/tmp`）は消えた
- `shutdownTime`を20秒後にすると19.3秒後に`Sandbox`が消え、PVCとPodも残らなかった
- イメージの取得時間は含まない

### 実行とファイル転送（Kubernetesのexec）

| 確認 | 結果 |
|---|---|
| `true`の実行（20回） | 中央値0.24秒（最大0.45秒） |
| 終了コード、標準出力と標準エラーの分離、標準入力 | いずれも動く |
| 標準出力50MB | 1.0秒、欠けなし |
| `sleep 1`を20本同時 | 2.6秒、失敗なし |
| 転送1MB／10MB／100MB（`exec -i`と`cat`、sha256一致） | 上り0.30／0.31／1.25秒、下り0.24／0.35／1.18秒 |
| `kubectl cp`（1MB） | 往復で一致 |
| port-forward | **gVisorのPodでは使えない**（ホスト側から`connection refused`） |
| 別NamespaceのPodからPodのIPへのHTTP | 通る（約0.03秒）。CiliumNetworkPolicyで許可していないNamespaceからは失敗 |

- **クライアントを中断（SIGINT）しても、中のコマンドは動き続けた。** 実行の時間切れと中止は、作業場所の中で実現する必要がある（`timeout`を付けると終了コード124で止まった）

### 外向き通信（CiliumのFQDN指定）

`pypi.org`の443だけを許可し、DNSも`pypi.org`だけを許可した。

| 宛先 | ポリシーなし | FQDNのみ | FQDN＋`serverNames` |
|---|---|---|---|
| `https://pypi.org/` | 通る | 通る | 通る |
| `https://example.com/` | 通る | 名前解決で失敗 | 名前解決で失敗 |
| `1.1.1.1:443`（IP直接） | 通る | 失敗 | 失敗 |
| Kubernetes API（`10.96.0.1:443`） | 通る | 失敗 | 失敗 |
| `pypi.org`のIPに、SNI `www.python.org` | 通る | **通る** | 失敗（接続が切られる） |
| `pypi.org`のIPに、SNI `pypi.org`、`Host: www.python.org` | 未確認 | 未確認 | **通る**（Python.orgの内容が返る） |

- FQDN指定は解決されたIPを許可するため、同じCDNのIPを使う別のホストに届く。`serverNames`はSNIの違いを塞ぐが、TLSの中の`Host`は見ない
- つまり、試した構成（FQDN指定と`serverNames`）では、宛先の名前を厳密には制限できない。CiliumでTLSを終端してHTTPの`Host`を見る構成は試していない。悪意ある入力で動くエージェントがデータを持ち出すことまで防ぐには、TLSを終端して`Host`を確かめる中継が要る（[設計書](../design/agent-platform-design.md) 8章の「外向き通信の中継」）

### 資源

| 対象 | Podのcgroupのメモリ |
|---|---|
| 何もしていないgVisorのPod | 約23.6MB |
| 同じ内容のruncのPod | 約2.8MB |

このほか、Podごとにcontainerdのshimがcgroupの外で約7〜9MB（RSS）を使う。

### execをadmissionで絞れるか

`spike-exec`のNamespaceだけに適用したValidatingAdmissionPolicy（`CONNECT`。条件は名前が`ws-`で始まる）で、`exec`、`attach`、`kubectl cp`を試した。

| 確認 | 結果 |
|---|---|
| `ws-`で始まるPodへのexec | 通る |
| 他の名前のPodへの`exec`／`attach`／`cp` | 拒否される |
| ポリシーから見えるもの | `operation=CONNECT`、`subResource`、`request.name`、`request.namespace`。`object`は`PodExecOptions`／`PodAttachOptions`で、**Podのラベルは見えない** |

`port-forward`は試していない。

### Ciliumの拒否ルールと許可ポリシー

すべてを許可するNetworkPolicyがあるNamespaceで、ラベルを付けたgVisorのPodだけに`egressDeny`／`ingressDeny`（`toEntities: [all]`／`fromEntities: [all]`）をかけた。

| 確認 | 拒否なしのPod | 拒否ありのPod |
|---|---|---|
| `1.1.1.1:443` | 通る | 失敗 |
| Kubernetes API | 通る | 失敗 |
| DNS | 通る | 失敗 |
| 別のPodからの接続（ingress） | 未確認 | 失敗 |

拒否ありのPodでも、Kubernetesのexecは動いた。ノード（ホスト）からの接続と、拒否が反映されるまでの時間は測っていない。

## 実装前の追加の確認（2026-12-13）

[workspace-design.md](../design/workspace-design.md) 10章の確認1。開発用のKind（Kubernetes 1.37.0、containerd 2.3.4、Cilium、gVisor）で行った。

### 拒否ポリシー

作業場所のラベルを持つgVisorのPodに、設計書5章の拒否ポリシーを掛け、許可の除外を忘れた場合を模して全Podに全ての外向きを許すNetworkPolicyも置いた。

| 確認 | 結果 |
|---|---|
| ポリシーがある状態でPodを作り、起動直後から公開IP、APIサーバー、DNSを試す（5 Pod×15回） | 1回も通らない。作業場所のラベルが無い対照のPodは全て通る |
| 実行中のPodに後から拒否を足す（3回） | 約1秒以内に閉じ（時刻は秒単位）、削除するまで開き直らない |
| `INTERNET`の許可（設計書5章のNetworkPolicy） | 公開IPと公開の名前に通る。APIサーバー、同じNamespaceのPod、ノードのkubelet、`169.254.169.254`には通らない |
| 内向き（別のPodから作業場所へ） | `INTERNET`と`NONE`のどちらも失敗。拒否を外すと通る |

### 別クラスタへのexec

使い捨ての1ノードのKindクラスタ（runc、kindnet。開発用のKindと同じDockerネットワーク）を作り、開発用KindのPodから実行した。権限は`pods`の`get`と`pods/exec`の`create`だけ。

| 確認 | 結果 |
|---|---|
| 実行（WebSocketとSPDY） | 標準出力と標準エラーが分かれ、終了コードが返る |
| `ws-`で始まらないPod | ValidatingAdmissionPolicyが拒否し、理由が返る |
| 中で`timeout 2`を付けた`sleep 30` | 約2秒で終了コード143（busyboxの`timeout`） |
| `true`を20回続けて実行 | 合計約1.4秒 |

実環境の、クラスタ間のロードバランサーやファイアウォールを通る経路は確かめていない。

### ファイル転送が欠ける条件

`exec -i`の標準入力で4MiBを送ると、runcのPodでは途中で欠けても終了コードが0になった（開発用Kindで10回中0回しか揃わない。`cat`でも`head -c`でも同じ）。gVisorのPodでは10回とも揃った（読み出しも同じ）。原因は調べていない。欠けが成功に見えるため、`WriteFile`は書いた後に大きさとハッシュを照合する。

## 作業場所のADRで決めること

| 論点 | 選択肢と注意 |
|---|---|
| 実行の経路 | Kubernetesのexec: 追加の常駐が無い。minerva側の部品に`pods/exec`の権限が要り、この権限はPodを選ばないため、admission policyで作業場所のPodに限る必要がある。`sandboxd`: 認証が無く、NetworkPolicyだけが境界になる |
| agent-sandboxの採用 | 起動、停止、期限、ウォームプールが揃う。APIはbetaで、execは別に要る |
| 外向き通信 | 許可した宛先の制限をCiliumで始めるか、最初から中継を持つか。上の`Host`の抜け道を受け入れるかで決まる |
| Taskとの関係 | `Sandbox`の`shutdownTime`にTaskの期限を使える |

## 確かめていないこと

- CiliumのTLS終端（`terminatingTLS`／`originatingTLS`）で`Host`を制限できるか。作業場所に独自のCAを信頼させる必要がある
- マルチクラスタ（ADR-0097）の実環境の経路（2台のKindの間では確かめた。上の「別クラスタへのexec」）
- `sandboxd`と`sandbox-router`の動作
- 新しいノードでのイメージ取得を含む起動時間、数百の作業場所を置いた場合
- 本番のCSIでのPVC（ここはlocal-path）
