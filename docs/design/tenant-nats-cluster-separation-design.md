# テナント NATS クラスタ分離: 設計

状態: 実装済み（2026-12-12 に Vultr の実 VM で確認。3 ノード R3 と LoadBalancer 経由は未確認。2026-12-05。決定は [ADR-0150](../adr/0150-dedicated-tenant-nats-cluster-behind-a-load-balancer-without-traefik.md)、accepted）。kind のスパイクで、Go の変更なしに動くことを確認済み（[結果](../spikes/tenant-nats-cluster-separation-spike.md)）。実装の順序は [tenant-nats-cluster-separation-implementation-todo.md](../todo/tenant-nats-cluster-separation-implementation-todo.md)。

関連: PubSub の設計 [pubsub-service-design.md](./pubsub-service-design.md)、Storage の分離 [storage-cluster-separation-design.md](./storage-cluster-separation-design.md)（同じ考え方）、クラスタ構成 [cluster-topology-design.md](../architecture/cluster-topology-design.md) 3.5。

## 1. 目的と位置づけ

テナント NATS（`nats-tenant`。operator mode、1 Project = 1 Account、JetStream R3）を、Platform とは別の K8s クラスタ（**NATS クラスタ**）に置けるようにする。

1. **隔離**: Account 数に比例するメモリ（8,000 Account で約 2.3GiB）と JetStream のディスク、障害を、Platform の Node から切り離す。
2. **独立したスケール**: Platform と無関係に、NATS のノードとディスクを足せる。

テナント NATS 自体を複数のクラスタに分ける（Account をクラスタに割り当てる。スケーラビリティレビューの未決事項D-11）のは本書の範囲外。本書は「1 つのテナント NATS を、別クラスタ 1 つに置く」。

### 構築者が選べる配置

| | A. 同居（既定） | B. 専用 NATS クラスタ |
|---|---|---|
| NATS の置き場所 | Platform クラスタ（`nats-tenant`） | 別の K8s クラスタ |
| 向く規模 | 小さく始める、開発、OSS の最小構成 | メモリ・ディスク・障害を切り離したい |
| 追加の資源 | なし | クラスタ 1 つ分 |
| 選ぶ方法 | 既定のまま | pubsub-admin の `config.natsURL` / `publicNATSURL` と `nats.<domain>` の DNS を、NATS クラスタの LoadBalancer に向ける。Platform の Traefik の `tenantnats` を無効にする |
| 追加で要る運用 | なし | 2 クラスタ間の秘密材料の整合、LB の送信元制限、証明書（4.2〜4.4） |

方針: 既定は同居のまま。アプリケーションのコード・API・利用者の見え方は変えない。

## 2. 構成

```mermaid
flowchart LR
  subgraph P["Platform クラスタ"]
    ps["pubsub-admin<br/>(Converger / 署名鍵 / sys.creds)"]
    disp["function-trigger-dispatcher"]
    pg[("Postgres<br/>(正本)")]
  end
  subgraph N["NATS クラスタ"]
    lb["LoadBalancer<br/>(4222 / TLS)"]
    nats["nats-tenant<br/>(operator mode / JetStream)"]
  end
  subgraph W["ワークロードクラスタ"]
    app["テナントの Pod<br/>/ dispatcher"]
  end
  ps -- "system account / Account 管理" --> lb
  disp -- "user JWT" --> lb
  app -- "user JWT (TLS-first)" --> lb
  lb --> nats
  ps --- pg
```

- **NATS クラスタは「ワークロードクラスタ」ではない。** テナントの Pod を載せず、project-admin のクラスタ一覧（fill-first の配置対象）にも登録しない（Storage の D6 と同じ）。
- **コントロールプレーンは Platform に残す。** pubsub-admin、Postgres（正本）、署名鍵・operator 鍵の Secret は Platform。NATS クラスタには Minerva の Go サービスを置かない。
- **データ経路に Platform の Traefik は入らない。** 公開名 `nats.<domain>` を NATS クラスタの LB に向ける。[^vultr-no-lb]

## 3. 確認済みの事実（スパイク）

kind の 2 クラスタ（wl2 を NATS クラスタ役）。詳細は[スパイク結果](../spikes/tenant-nats-cluster-separation-spike.md)。

| 項目 | 結果 |
|---|---|
| コード変更の要否 | 不要。pubsub-admin の 2 値と Secret のコピーだけ |
| 既存 Account の再収束 | pubsub-admin の再起動だけで、全 Account の JWT と JetStream が新クラスタに作り直された |
| e2e | 発行・publish・subscribe、Topic 間・Project 間の隔離が新クラスタ越しに通る |
| Platform の Pod からの到達 | client port に届く（dispatcher の名前空間を含む） |

**未確認**: ワークロードクラスタの Pod からの接続、TLS、3 ノードの R3、Function の PubSub トリガの実接続、環境 Namespace の egress。TODO Phase 4。

## 4. 設計

### 4.1 向き先

利用者は 2 つ。共通値は要らない（Storage の 10 か所超と違う）。

| 利用者 | 設定 | 備考 |
|---|---|---|
| pubsub-admin | `config.natsURL`（自分が接続する先）、`config.publicNATSURL`（`IssueCredentials` で返す先） | 本番（OCI）は両方 `tls://nats.<domain>:4222` の同じ名前 |
| dispatcher・テナントの Pod | `IssueCredentials` の応答の URL | 固定値を持たない。`nats.<domain>` のままなので変更なし |

### 4.2 入り口と TLS

- NATS クラスタに **LoadBalancer Service**（4222 のみ）を置き、NATS 自身が TLS を終端する（チャートの `tls.secretName` は既に必須）。Traefik は置かない（ADR-0150）。
- クライアントは `TLS-first`（`handshake_first: auto`）のまま。SNI での振り分けは要らなくなるが、Platform 側の既存クライアント設定（`natsTLSFirst`）を変える必要はない。
- 証明書の SAN は `nats.<domain>`。CA の信頼は、ワークロードクラスタは既存の `platform-ca`、Platform は pubsub-admin が既に同じ名前で検証している（OCI）。
- 6222（クラスタ内ルート）・8222（モニタ）は LB に出さない。
- チャートの client Service は ClusterIP 固定なので、`service.type` と `loadBalancerSourceRanges` を値で指定できるようにする。

### 4.3 名前（DNS）と Platform の Traefik

- `nats.<domain>` の公開 DNS と、Platform 内の CoreDNS の書き換え（OCI は `coredns-custom`）を、NATS クラスタの LB に向ける。
- 分離時は Platform の Traefik の `tenantnats` entryPoint（`ports.tenantnats`）・ルーター（`tenant-nats-routers.yml`）・NetworkPolicy の許可を描画しない。
- ワークロードクラスタ側の `clusters verify` の entrances（`nats`、4222）は名前で見るので変更不要の見込み。実機で確認する（Phase 4）。

### 4.4 秘密材料の置き場所

| 材料 | 置き場所 | 理由 |
|---|---|---|
| `auth.conf`・`operator.jwt`（`nats-tenant-auth`） | NATS クラスタ | nats-server が読む |
| `sys.creds`（`nats-system-creds`） | Platform | pubsub-admin が system account で接続する |
| Account の署名鍵・operator signing 鍵・operator identity 鍵 | Platform | pubsub-admin が署名する（ADR-0107）。identity 鍵は信頼の根で、ローテーションしない |

- `scripts/pubsub-dev-nats -production` は 1 つの KUBECONFIG に両方を作る。**2 つの kube context（Platform と NATS クラスタ）を受け取り、それぞれに置く**ようにする（実装の中心）。
- 完成済みのセットアップは触らない（system account の鍵はそこにしか無い）という現在の性質を保つ。片方のクラスタだけ作り直すと、resolver と operator 鍵が食い違う。RUNBOOK に手順を書く。

### 4.5 NetworkPolicy

- `nats-tenant` の NetworkPolicy は、client port（4222）の許可元が `clientFrom` と `adminFrom`（Pod セレクタ）。別クラスタでは Pod セレクタが効かない。
- 分離時は `adminFrom` を空にし、LB からの到達を `clientFrom`（LB の経路に応じた ipBlock や `fromEntities`）で許可する。pubsub-admin と dispatcher も LB 経由なので同じ扱い。
- 6222・8222 は NATS クラスタ内の replicas だけ。`adminFrom` を空にするとモニタ port は replicas だけになる（Platform の pubsub-admin はモニタ port を使わない。`$SYS` は client port）。
- 環境 Namespace の egress（ADR-0081）: LB の IP が `egressDenyCIDRs` の外なら届く。内なら ipBlock を足す。Storage の `storageAddrs` 検証と同じ形の起動時検証を入れた（D6）。内なら `allow-egress-tenant-nats`（`tenantNATSCIDRs`）で 4222 だけ開ける。

### 4.6 状態とバックアップ

- 正本は Postgres。Account JWT・Stream・Consumer は Converger が 5 分ごとに再適用するので、NATS クラスタを失っても再構築できる。
- 失うのはメッセージだけで、これは配置によらず設計上の前提（バックアップなし）。分離しても変わらない。
- NATS クラスタが単独で失う PVC の影響範囲は、Platform から切り離される（利点）。operator 材料と identity 鍵の保全は、これまでどおり RUNBOOK。

### 4.7 監視

- ストレージ予約率などの NATS の指標は、pubsub-admin が `$SYS` 経由で取って出している（`minerva.pubsub.nats.storage.reserved_ratio` など）。NATS クラスタが落ちると収束の失敗として Platform 側で見える。
- NATS サーバー自身の `/metrics` を別途 scrape する必要があるかは**未確認**（チャートに exporter はなく、8222 は probe だけ）。Storage の D4 と同じく、NATS クラスタ内の Prometheus を federation で渡す（D5）。chart の `metrics.enabled` が exporter を sidecar で動かし、`deploy/cluster/nats-cluster/prometheus-values.yaml` が置き場所。

### 4.8 障害時の振る舞い

- NATS クラスタが落ちる: メッセージの送受信、`PublishMessage` / `PeekMessages` / `GetUsage`、Function の PubSub トリガが止まる。Topic・Subscription の作成・削除の RPC は行を書くだけなので成功し、復旧後に収束する。コントロールプレーン（IAM、Project、Application の CRUD）は止まらない。
- Platform が落ちる: NATS は Account JWT を保持しているので、既存の資格情報での送受信は続く。新しい資格情報の発行と収束は止まる。
- 実機での確認は TODO Phase 5。

## 5. 切り替え（既存データがある場合）

リリース前なので移行は要らない。分離を本番データの入った後で行う場合は、メッセージは移さず（元々バックアップ対象外）、Account・Stream・Consumer は Converger が新クラスタに作り直す。手順（DNS の切り替え順、旧クラスタの縮退、取りこぼしの確認）は [RUNBOOK](../guides/RUNBOOK.md) の「Switching an existing deployment …」に書いた（実機での通しは未確認）。

## 6. 決めること

| # | 問い | 状態 |
|---|---|---|
| D1 | 入り口の方式 | **決定（ADR-0150）: LB 直。Traefik は置かない** |
| D2 | クラスタ間の TLS | **決定（2026-12-05）: NATS 自身のサーバー TLS のみ。送信元は LB と NetworkPolicy で絞る** |
| D3 | ホスト名 | **決定（2026-12-05）: 変えず、DNS を向け直す** |
| D4 | 秘密材料のブートストラップ | **決定（2026-12-05）: スクリプトが 2 つの kube context を受け取る** |
| D5 | NATS サーバー自身の監視 | **決定（2026-12-05）: NATS クラスタ内の Prometheus と federation（Storage の D4 と同じ）。chart に `metrics`（prometheus-nats-exporter の sidecar）を足し、pubsub-admin の `$SYS` 指標は今のまま** |
| D6 | 環境 Namespace の egress の検証を起動時に入れるか | **決定（2026-12-05）: 入れる。Orchestrator の `PLATFORM_TENANT_NATS_CIDRS`（ipBlock、4222 のみ）と `PLATFORM_TENANT_NATS_ADDRS`（拒否範囲の内で ipBlock が覆わなければ起動失敗）。Storage の `storageAddrs` と同じ形。実クラスタでの到達確認は未了** |
| D7 | LB のない環境（ベアメタル・k3s）の入り口 | NodePort か MetalLB など。実環境が決まったら |

## 7. 範囲外

- テナント NATS 自体の複数クラスタ化（Account のクラスタ割り当て、Project 間共有の扱い）。D-11。
- NATS クラスタ自体の作成・自動スケール（ADR-0146/0147 はワークロードクラスタ向け）。当面は手動。
- Platform 用の `nats`（PROJECT_STATE などのイベント）。別のクラスタで、本書の対象外。

[^vultr-no-lb]: Vultr の検証環境（`deploy/infra/vultr/`、2026-12-10）は費用のため Load Balancer を作らず、`nats.<domain>` を NATS ノードの IP に向けてノードのポート（`nats_client_port`）で受け、送信元は Vultr の Firewall で絞る。そのため PROXY protocol による接続元 IP の保持はこの環境では確かめない。本番の経路（LB 直）は変えない。
