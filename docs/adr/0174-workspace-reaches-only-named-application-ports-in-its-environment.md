# ADR-0174: 作業場所は、同じEnvironmentの指定したApplicationのポートにだけ届く（中継もミドルウェアも同じ仕組み）

**Date**: 2026-12-18（2026-12-19改訂）
**Status**: accepted
**Deciders**: lon9, Claude

## Context

作業場所の`network`は、`NONE`（全て拒否）と`INTERNET`（公開インターネット全体）の二択である（[ADR-0161](0161-workspaces-are-gvisor-pods-run-over-kube-exec-with-no-network.md)）。[ADR-0173](0173-workspace-constraints-are-relaxed-except-the-safety-base-and-a-large-plan-is-added.md)は、この二択を外す制約に入れ、許可の範囲を別のADRで決めるとした。届けたい先は2種類ある。

1. **決まった宛先の外部サイト**（`go.dev`、GitHubなど）。Phase 5の並列開発。
2. **一時的に立てたミドルウェア**（Postgres、Redis、Kafkaなど）。デバッグや、`testcontainers`を使えない作業場所での結合テスト。作業場所はDockerもコンテナも使えない（gVisor）ので、ミドルウェアは別のPodで動かし、作業場所のアプリから接続する。

2026-12-13のスパイク（[結果](../spikes/agent-workspace-spike-results.md)「外向き通信」）で、CiliumのFQDN指定は、解決されたIPを許可するため、同じCDNのIPを使う別のホストに届くと分かっている。`serverNames`はSNIの違いを塞ぐが、TLSの中の`Host`は見ない。[ADR-0081](0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)は、Cilium固有の機能を使わない方針である。

守りたいもの: 悪意のある入力で動くエージェントが、作業場所の中のソースや出力を外へ持ち出すこと。作業場所には秘密を置かない（安全の土台）ので、被害の主な対象はソースと作業結果である。

1と2は、同じ形で解ける。**作業場所を、同じEnvironmentの指定したApplicationのポートにだけ届かせる。** 1は、そのApplicationが利用者の中継になる。2は、そのApplicationがミドルウェアになる。プラットフォームは、中身（中継かミドルウェアか、どの言語か）に依らない（ADR-0173の決定3）。

## Decision

1. **プラットフォームは、宛先の名前では絞らない。** FQDN指定のNetworkPolicyは作らない。名前を厳密には制限できず、Cilium固有になるため。
2. **作業場所の通信先として、同じEnvironmentのApplicationを、ポートごとに許可できるようにする。** 中継の許可する宛先、TLSの終端と`Host`の確認、ミラーやキャッシュは、中継のApplicationが持つ。ミドルウェアの設定、認証、データは、ミドルウェアのApplicationが持つ。
3. **`Workspace`に、`network`とは別のフィールド`application_access`（繰り返し）を足す。** 要素は`application`（名前）と`ports`（1個以上）。作成時に決め、不変である。`network`の値（`NONE`、`INTERNET`）は変えない。第3の値は足さない。これで、複数のApplication（例: Postgresとプロキシ）への許可と、`INTERNET`との併用の両方が、値の組み合わせの爆発なしに表せる。
4. **許可の範囲は、指定したApplicationのPodの、指定したポートへのTCPだけ。** 作業場所側のegress許可と、対象のPod側のingress許可の両方を、`WorkspaceReconciler`が作る。DNSは、作業場所が名前解決する分だけ（kube-dns）許可する。作業場所から対象のApplicationへは、Serviceの名前で届く。
5. **権限は`useInternet`と別に`workspace.workspaces.useApplication`を足し、adminの段に置く。** 同じEnvironmentのApplicationへ届くことは横の移動になる。writerに自動では含めない。`INTERNET`と併用するなら、両方の権限が要る。定義済みロールは、必要になるまで足さない。
6. **対象の検証。** 作成時に、同じEnvironmentの`Available`なApplicationであり、指定したポートを持つことを確かめる。Applicationが消えたら、その許可のポリシーも消し、作業場所はその分だけ届かなくなる（失敗側に倒す）。
7. **外さない制約は変えない。** APIサーバー、メタデータ、他のProject、同じNamespaceの他のPod（指定していないもの）へは届かない。許可は、指定したApplicationの指定したポートだけ。マルチクラスタでは、作業場所と同じクラスタのApplicationだけに限る。
8. **片付けは、既存のTaskの寿命に従う。** ミドルウェアのApplication、作業場所、許可のポリシーは同じEnvironmentにあり、Taskが閉じるか期限が来ると、Environmentごと消える。専用の後始末は足さない。

## 前提として確かめること

ミドルウェアの多くはHTTPではなくTCPで話す。現在のApplicationの種類は、WEB（HTTPで公開され、ホスト名を持つ）とWORKER（公開せず、Releaseはcontainer portを持たない。[ADR-0085](0085-worker-application-kind-and-job-crd-on-native-batch.md)）の2つである。

- WORKERはcontainer portを持たないので、そのままでは、Serviceを作れず、指定したポートを許可する対象にならない。
- WEBにすると、公開用のホスト名とIngressRouteが付く。デバッグ用のDBを公開する形は望ましくない。
- **この前提は[ADR-0177](0177-worker-applications-may-declare-an-internal-tcp-port.md)で決めた**: workerが、クラスタ内だけのTCPポートを1つ宣言できる（ClusterIPのServiceだけが付き、公開されない）。ADR-0177の実装が先で、本ADRの実装はその後に始める。

## 実装の状況（2026-12-19）

実装した（Kindでの確認は下に記録）。ADRの案から変えた点を先に書く。

- 許可のポリシーは、`EnvironmentReconciler`ではなく`WorkspaceReconciler`が、Podを作る前に作る。Workspaceごとの許可で、Environmentの共通の資源ではないため。ポリシーの所有者はWorkspaceで、Workspaceが消えると消える。
- Applicationが消えたとき、ポリシーを積極的には消さない。ポリシーはApplicationのidのラベルでPodを選ぶので、Applicationが消えると何も選ばず、何も開かない（届かなくなる点は同じ）。
- CiliumのPod外向き拒否は許可に勝つため、`paas.dev/workspace-access=true`のPodだけ外向きの拒否の対象から外した（内向きの拒否は変えない）。このラベルと、許可が選ぶ`paas.dev/workspace-id`は、admission（`confine-workspace-pods`）が固定する。
- 対象のApplicationのポートは、有効なReleaseの`container.port`と一致することを、作成時に確かめる（WEBも同じ）。

- [x] 前提: [ADR-0177](0177-worker-applications-may-declare-an-internal-tcp-port.md)の実装（workerのクラスタ内TCPポート）
- [x] `Workspace`に`application_access`（`application`と`ports`の繰り返し、不変。最大4件、各1〜4ポート）を足す
- [x] 権限`workspace.workspaces.useApplication`の新設（adminの段。定義済みロールには入れない）
- [x] 作成時の検証（同じEnvironmentで同じProjectの`Ready`なApplicationで、有効なReleaseのポートであること）
- [x] 作業場所のegress許可と対象Podのingress許可（指定したポートのTCPだけ）。DNSはkube-dnsの53番だけ
- [x] CLI（`--application <name>:<port>[,<port>]`）、SDK（proto生成）、Console（通信の列と、作成フォームでの許可Applicationとポートの指定）、MCP・docsの更新
- [x] CRD・admission・Orchestrator（envtest）・サービス・CLI・Consoleのテスト
- [x] Kindでの確認（2026-12-20、`kind`プロファイル）。TCP 5432を待つ`worker`（busybox、`USER 1000`）を相手にした（`psql`ではなくbashの`/dev/tcp`）:
  - `application_access`付きの作業場所は、`<Application id>:5432`に名前で届き、`pong`が返る。DNSは通る。最初は名前（`pgmock`）で引けなかった: Serviceの名前がApplicationのidのため。`ApplicationReconciler`が、ポートを持つworkerに、名前からidのServiceへ引くExternalName Serviceを足すようにした（同じ名前の別のServiceがあれば触らない）。
  - 同じ作業場所から、指定していないポート（同じPodの5433）、同じNamespaceの他のPod（CNPGの5432、別Applicationの8080）、公開インターネット（1.1.1.1:443、`go.dev:443`）へは届かない（タイムアウト）。
  - `application_access`の無い作業場所は、Applicationにも届かない。
  - `INTERNET`と併用した作業場所は、Applicationと公開インターネット（443）に届き、同じNamespaceの他のPodには届かない。
  - 指定していないポート（`pgmock:6379`）と存在しないApplicationは、作成時に`FAILED_PRECONDITION`で断られる。
  - 作業場所を消すと、二種類のポリシーも消える。
  - Applicationを消すと、Pod、Service、別名のServiceが消え、名前でも旧IPでも届かなくなる（Podが終了処理の間だけは旧IPに届く）。ポリシーは作業場所を消すまで残るが、何も選ばない。

## Alternatives Considered

### Alternative 1: FQDN指定（CiliumNetworkPolicyの`toFQDNs`）
- **Pros**: 利用者は宛先の名前を書くだけ。常駐が増えない。
- **Cons**: 同じCDNの別のホストに届く。名前では持ち出しを防げない。Cilium固有。
- **Why not**: 守りたいものを守れない。安全を言えない機能は足さない。

### Alternative 2: プラットフォームが宛先の中継やミドルウェアを持つ
- **Pros**: 利用者は設定だけで済む。
- **Cons**: 常駐が増える（省リソースの基準）。TLSを終端するなら独自CAが要る。言語、宛先、ミドルウェアの事情がプラットフォームに入る。
- **Why not**: ADR-0173の決定3（言語に依らない仕組みだけ）に反する。ミドルウェアごとの機能は、Applicationで足りる。

### Alternative 3: `network`に第3の値`APPLICATION`を足す（本ADRの初版）
- **Pros**: 値が1つ増えるだけで、単純。
- **Cons**: 対象が1つに限られ、Postgresとプロキシを同時に使えない。`INTERNET`との併用を値で表せない。ポートを指定できない。
- **Why not**: ミドルウェアの用途で、複数とポート指定が要るため、別のフィールドに分けた。

### Alternative 4: 作業場所の中でミドルウェアをプロセスとして動かす
- **Pros**: 通信を開けない。起動が速い。追加のPodが要らない。
- **Cons**: 開発用イメージに入れたミドルウェアだけが対象。任意のミドルウェアは動かせない。作業場所の資源（CPU、メモリ、ディスク）を共有する。
- **Why not**: 「任意のミドルウェア」の要求を満たさない。ただし、通信を開けない最も安全な案なので、特定のミドルウェア（Postgresなど）には併用してよい。

### Alternative 5: 今のまま（`NONE`か`INTERNET`）
- **Pros**: 変更なし。
- **Cons**: 取得先を絞りたい、またはミドルウェアに届きたい利用者は、全開の`INTERNET`を使うしかない。しかし`INTERNET`では、同じEnvironmentのApplicationにも届かない。
- **Why not**: 需要がある。

## 許可の範囲と最も安全な案

| 案 | 作業場所が届く先 | 持ち出しを防げるか |
|---|---|---|
| `NONE`（`application_access`なし） | なし | 防げる（最も安全） |
| `application_access`（本ADR） | 指定したApplicationの指定したポートだけ | 相手の作りしだい。中継が`Host`を確かめる、ミドルウェアが外へ出られない、なら防げる |
| `INTERNET` | 公開インターネット全体 | 防げない |

- 最も安全なのは`NONE`のままで、ソースと依存を`exec`のファイル転送で入れ、ミドルウェアは作業場所の中のプロセスとして動かすこと（Alternative 4）。
- `application_access`は、`NONE`より広く、`INTERNET`より狭い。プラットフォームが保証するのは、作業場所が指定したApplicationの指定したポート以外へ出られないことだけ。
- 指定したApplicationが公開インターネットへ出られるなら、そこが持ち出しの経路になる。中継の設定の誤り、ミドルウェアの外向き通信は、利用者の責任である。ミドルウェアのApplicationは、外向き通信の無い環境で動かすのを勧める。
- ミドルウェアに入れる値（接続情報、パスワード）は、Secretから渡す。作業場所に秘密を置かない原則は変えない。接続情報は、Applicationの側で作り、人かエージェントが作業場所のアプリへ環境変数として渡す。

## Consequences

- 作業場所のNetworkPolicyに、指定したApplicationごとのegress許可と、対象Pod側のingress許可が加わる（`paas.dev/workspace-access`のラベルで対象を結ぶ）。`EnvironmentReconciler`の許可ポリシーの除外は、全て変わらない。
- `Workspace`のprotoに`application_access`が加わる。3言語のSDK、CLI、MCP、docsを同じ変更で直す（AGENTS.mdの方針に従い、互換の仕組みは足さない）。
- 作業場所は、作り直さない限り、許可を変えられない（不変）。
- ミドルウェアのApplicationを足す手順（イメージのRegistryへの登録、Secretの渡し方）は、プラットフォームの機能ではなく、利用者の手順書に書く。
- 決定済み（2026-12-19承認）: フィールド名`application_access`、権限名`useApplication`、`INTERNET`との併用（両方の権限が要る形で許す）、前提の解決方法（[ADR-0177](0177-worker-applications-may-declare-an-internal-tcp-port.md)）。
