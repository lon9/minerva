# ワークロードクラスタの pull-through キャッシュ: 設計

状態: 決定済み・未実装（2026-12-06。決定は [ADR-0151](../adr/0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)、accepted）。kind のスパイクで成立を確認済み（[計画と結果](../spikes/zot-pull-through-cache-spike-plan.md)）。実装の順序は [zot-pull-through-cache-implementation-todo.md](../todo/zot-pull-through-cache-implementation-todo.md)。

関連: [ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)、[scalability-design.md](../architecture/scalability-design.md) 4.5、[ADR-0132](../adr/0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)（Pod 由来の認可）、[ADR-0098](../adr/0098-service-group-role-grants-with-declared-grantable-roles.md)（サービスグループ）。

## 1. 目的と範囲

**目的は、Platform の zot に集まる pull 帯域を減らすこと。** 2 クラスタ目以降のノードが、同じイメージを繰り返し Platform から取らないようにする。

範囲外: Platform 停止中の新規 Pod 起動（トークン発行が Platform の `registry-admin` にあるため）、push の律速、zot 本体の複数化、本番相当の負荷試験。

不変の前提: zot は Platform に 1 か所。Project 単位の認可は ADR-0132 のまま。キャッシュ経由で他 Project のイメージが読めてはならない。

## 2. 構成

```mermaid
flowchart LR
  subgraph W["ワークロードクラスタ"]
    kubelet["kubelet<br/>(credential provider)"]
    cd["containerd<br/>(hosts.toml ミラー)"]
    cache["zot キャッシュ<br/>(sync onDemand / ローカル PVC)"]
  end
  subgraph P["Platform クラスタ"]
    up["zot (上流 / S3)"]
    ra["registry-admin<br/>(/token)"]
  end
  kubelet -- "Pod の SA トークン" --> ra
  ra -- "短命 bearer トークン" --> kubelet
  kubelet --> cd
  cd -- "1. pull (resolve)" --> cache
  cd -. "2. キャッシュが落ちたとき" .-> up
  cache -- "未取得のみ: sync の Basic 資格情報で取得" --> up
```

- Pod のイメージ参照（Platform の公開ホスト名）は変えない。containerd の `hosts.toml` が、同じホスト名へのリクエストをキャッシュへ向ける。
- キャッシュは**マニフェストを要求された時点で全 blob を取得する**。以後の同じイメージは上流へ行かない（ダイジェスト指定）。
- 上流が配るバイトは「イメージの種類数 × サイズ」。ノード数・再 pull 回数に依存しない（同時初回でも 1.0 倍）。

## 3. 認可

| 経路 | 資格情報 | 検証 |
|---|---|---|
| kubelet → キャッシュ | Pod 由来の短命 bearer トークン（pull のみ） | キャッシュの `http.auth.bearer`（上流と同じ cert）。`accessControl` なし |
| キャッシュ → 上流 | sync 用 ServiceAccount の Basic（`client_id`/`client_secret`） | 上流が `/token` で puller を確認 |

- 他 Project のトークンは、キャッシュ済みでも 401。拒否されたリクエストでは上流への取得は走らない（認可は sync より前）。
- **sync 用 SA は、クラスタごとに 1 つの通常の ServiceAccount**。信頼済みサービスとして登録しない。内部 Project の `registry-controllers` グループのメンバーにする。
- Registry は `OnProjectServiceEnabled` で、Project agent への puller（既存）に加えて、`GrantRoleToServiceGroup(puller)` でこのグループに puller を付ける（`PullerRoleName` は `grantable_roles` に宣言済み）。
- クラスタ追加は、SA を作ってグループへ入れるだけ。join の `cache-sync` 工程が、`registry-cache-sync-<id>` を作り、`IamPlatformAdminService.JoinServiceGroup`（Operator 専用。信頼済みには登録しない）で `registry-controllers` に入れ、資格情報をキャッシュ側の Secret `registry-cache/registry-cache-sync-credentials` に書く。`clusters remove` は `LeaveServiceGroup` で外す。クラスタ単位の失効は、除名か SA の無効化。
- **漏洩時の影響**: 資格情報が漏れると、キャッシュ経由でなく上流へ直接、Registry を有効にした全 Project の pull ができる。置き場所はキャッシュ zot の Secret だけ。
- **push**: キャッシュは読み取り専用にならない（publisher のトークンで blob upload 開始が 202）。ノードが持つのは pull 専用トークンなので通常は起きない。キャッシュへの到達元を、そのクラスタのノードだけに絞る（CiliumNetworkPolicy。他ノードは `remote-node` で、NetworkPolicy の `ipBlock` には当たらない）。

## 4. キャッシュ zot の設定

```jsonc
{
  "distSpecVersion": "1.1.0",
  "storage": {
    "rootDirectory": "/var/lib/zot",           // ローカル PVC。Platform の S3 には置かない
    "gc": true,
    "retention": { "policies": [{
      "repositories": ["**"],
      "deleteUntagged": false,                 // 必須。ダイジェスト指定のイメージを GC から守る
      "keepTags": [{ "patterns": [".*"] }]
    }]}
  },
  "http": { "port": "5000", "compat": ["docker2s2"],
    "auth": { "bearer": { "realm": "<上流の /token>", "service": "<registry サービス名>", "cert": "<上流と同じ cert>" } } },
  "extensions": { "sync": {
    "credentialsFile": "/etc/zot/sync-credentials.json",   // キーは host:port（スキームなし）
    "registries": [{ "urls": ["<上流>"], "onDemand": true, "maxRetries": 1, "content": [{ "prefix": "**" }] }]
  }}
}
```

- `credentialsFile` のキーに `http://` を付けると、資格情報が当たらず匿名扱いで 401 になる。
- `deleteUntagged: false` を外すと、既定の GC（`gcDelay` 1 時間）がタグの無いマニフェストを消し、次の pull が上流へ戻る。
- キャッシュは**ダイジェスト指定専用**。タグ pull だと、Docker schema2 のマニフェストが OCI へ変換されてダイジェストが変わる。

## 5. containerd ミラー

`/etc/containerd/certs.d/<registry host>/hosts.toml`:

```toml
server = "https://<上流>"
[host."https://<キャッシュ>"]
  capabilities = ["pull", "resolve"]
```

- ミラーが 401 を返すと、containerd は `server`（上流）へ直接取りに行く。認可は両方で維持される。
- キャッシュが停止（接続拒否）なら即時に、ハングなら約 90 秒の遅延で、上流へ落ちる。
- ノードへの配置は、join 時（ADR-0147）に行う（k3s のみ。ミラー先はノードの `127.0.0.1:<nodePort>`）。

## 6. 運用

- **容量**: zot に容量（バイト）ベースの追い出しは無い。満杯だと sync が失敗し、クライアントは 404（`MANIFEST_UNKNOWN`）を受ける。PVC の使用率を監視し（しきい値は実装時に決める）、拡張する。満杯のままなら、キャッシュを空にして作り直す（再取得は上流の帯域になる）。
- **上流での削除**: キャッシュに伝わらない。削除済みイメージは残るが、読めるのはその Project の puller トークンを持つ者だけ。容量の問題として扱う。
- **ハング対策**: キャッシュの readiness を短い間隔で見て、Service から外す。
- **資格情報のローテーション**: sync 用 SA の secret を作り直し、キャッシュの Secret を更新して Pod を再起動する。手順は RUNBOOK に書く。
- **既存 Project への初回付与**: スクリプトは作らない（ADR-0098 は再同期を実装せず、出荷前で既存の有効化 Project も無い）。導入前に有効化した Project は、RUNBOOK の手順で無効化→有効化する。

## 7. 実機確認と未確認

実機確認（2026-12-06、kind の 2 クラスタ。wl2 のキャッシュが Platform の zot を NodePort で上流にした。上流は平文 HTTP のため、チャートに `upstream.scheme` を足した）:

- **他クラスタ経路**: wl2 のノードの containerd がミラー経由で pull でき、キャッシュから Platform の zot への sync も通る（Cilium の `world`）。sync の出口に token realm のポートも要る（NodePort 構成では 30103。本番で realm が 443 なら不要）。
- **到達元の絞り込み**: ノードからは通り、別 Namespace の Pod はタイムアウトで拒否。NetworkPolicy の `ipBlock` ではキャッシュの Pod が居ないノードが拒否されたため、CiliumNetworkPolicy（`host`・`remote-node`）に変えた。
- **期限切れトークン**: 有効期間（300 秒）の直前は 200、直後は 401。
- **満杯**: sync が `no space left on device` で失敗し、キャッシュは 404。containerd は上流へ進み pull は完了した。失敗した sync も上流から層を取り始めるため、満杯のあいだは上流の帯域を余計に使う。
- **帯域**: 2 ノード同時の初回 pull で、上流のバイトはイメージサイズの 1.0 倍（203,691,918 バイト）。キャッシュなしなら 2.0 倍。キャッシュ済みイメージの 2 台目の pull は上流 0 バイト。
- **BuildKit のマニフェスト**: ビルドは OCI レイアウトを `crane push` でそのまま送るため、OCI マニフェストになる（コードの確認に加え、同形式の OCI マニフェストを wl2 のキャッシュ経由でダイジェスト指定で取得し、メディアタイプ・ダイジェストとも保たれることを確認した。BuildKit の実ビルドは未実施）。キャッシュは `compat: docker2s2` で、Docker 形式（skopeo の docker-archive 経由の bw 系）もダイジェストのまま取得できた。
- **失効（2026-12-06、IAM と registry の実機）**: 検証用の通常 SA を `JoinServiceGroup` で `registry-controllers` に入れると、有効化済み Project の pull トークンに `pull` が付き、上流の zot は認可を通す（存在しないリポジトリで 404）。`LeaveServiceGroup` で外すと、トークンの許可が空になり、上流は 401 になる。反映は、加入も除名も約 5 秒以内（1 秒後はまだ前の状態、5 秒後に切り替わる。原因は未調査）。確認は上流の zot へのトークン取得と GET までで、wl2 のキャッシュ経由の sync は、除名後の状態では行っていない。なお、この Kind の wl2 が使う sync 用の資格情報は、スパイクで作った SA（`sync-a`）で、`clusters join` の `cache-sync` 工程が作ったものではない。
- 同時に見つかった不具合: `maxRetries` だけで `retryDelay` が無いと zot が起動しない（チャートに `retryDelay` を追加）。

未確認:

- `clusters remove` 自体の工程（wl2 を除名すると Platform のリリースを書き換える重い作業のため、行っていない。`trusted-services` 工程が `LeaveServiceGroup` を呼ぶことは単体テストで確認）
- ノード 3 台以上での帯域（wl2 は 2 ノードまで。メモリ 15GB）
- 容量の初期値（イメージの総量の実測が要る）
