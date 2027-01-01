# pull-through キャッシュ 実装 TODOリスト

[zot-pull-through-cache-design.md](../design/zot-pull-through-cache-design.md) を実装可能な単位に分解したもの。各フェーズが RED→GREEN→REFACTOR を回せる単位。

関連: [ADR-0151](../adr/0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)、[スパイク結果](../spikes/zot-pull-through-cache-spike-plan.md)、[ADR-0098](../adr/0098-service-group-role-grants-with-declared-grantable-roles.md)。

> 状態（2026-12-06）: スパイク・設計・ADR-0151（accepted）、Phase 1〜3、Phase 4 の大半（kind の wl2 で確認）、Phase 5 の RUNBOOK・設計の更新まで。残りは、3 ノード以上の帯域、容量の初期値、OPS-08 / D-4 の更新。導入は 2 クラスタ目の前（OPS-08）。

## 方針

- Go の変更は、`registry` の `OnProjectServiceEnabled` と、join 時の SA 作成だけ。中心は チャート・values・NetworkPolicy・RUNBOOK。
- 互換性の考慮は不要（pre-release）。旧形式は残さない。
- 実クラスタの確認は kind の 2 クラスタ。wl2 は重いので、必要な確認のあいだだけ起動する。
- スパイクのスクリプト（`scripts/spike/zot-pull-through/`）は、検証用に残す。実装は別に作る。

## Phase 0: スパイクと決定

- [x] スパイク項目 1〜7（onDemand sync、認可、containerd ミラー、帯域、タグ・削除、容量、フォールバック）
- [x] ADR-0151（proposed → accepted は下記）・設計・本 TODO
- [x] ADR-0151 を accepted にする（未確認の 5 点は、実装時の確認として Phase 4〜5 に割り当て済み: 期限切れトークン・満杯時の 404・BuildKit のマニフェスト形式・クラスタ間経路は Phase 4、資格情報のローテーションは Phase 5 の RUNBOOK）

## Phase 1: Registry の付与（Go）

- [x] RED: `OnProjectServiceEnabled` が、Project agent への puller に加えて `GrantRoleToServiceGroup(puller)` を呼ぶテスト（fake の granter。既存の `services/registry` のテストに足す）
- [x] `AlreadyExists` は成功扱い、グループ未作成でも冪等に収束することを確認する（ADR-0098 の既存の性質）
- [x] 失敗したときは、有効化が明示的に失敗して補償される（既存の挙動を壊さない）
- [x] 既存の e2e（`e2e/service_group_grant_test.go` 系）に、sync SA（通常の SA、グループのメンバー）が有効化済み Project の puller として `CheckPermission` を通り、未有効の Project では通らないケースを足す

## Phase 2: sync 用 SA の作成とグループ加入

- [x] 加入の経路: 通常の SA をサービスグループへ入れる RPC が IAM に無かった（`RegisterTrustedSystemService` は信頼済みにしてしまう）。`IamPlatformAdminService.JoinServiceGroup` / `LeaveServiceGroup`（Operator 専用、グループが無ければ作る、冪等、監査あり）を新設し、SDK（`sdk/go/platformadmin`）に足した。2026-12-06 に利用者が選択
- [x] クラスタの join（ADR-0147）で、クラスタごとの通常の SA（`registry-cache-sync-<id>`）を作り、`registry-controllers` に加入させる（信頼済みサービスとしては登録しない）。工程名 `cache-sync`（`cli-operator/internal/clusters/join/cachesync.go`）。再実行ではシークレットを回さない（動作中のキャッシュが切れるため）。人の Operator でない実行者は、資格情報が既にあるときだけ通る
- [x] `client_id`/`client_secret` を、キャッシュ zot の Secret `registry-cache/registry-cache-sync-credentials`（キー `sync-credentials.json`、`{"registry.<platform domain>": {username, password}}`）に入れる。置き場所はこの Secret だけ。Namespace は join が作る（Phase 3 のチャートは作らず、この Secret も所有しない）
- [x] 既存の Registry 有効 Project への初回付与: スクリプトは作らない（2026-12-06 に利用者が選択。互換コードを書かない方針で、出荷前に既存の有効化 Project も無い）。導入前に有効化した Project がある場合の「無効化→有効化」は Phase 5 の RUNBOOK の注意書きにする
- [x] クラスタの除名による失効: `clusters remove` の `trusted-services` 工程が SA をグループから外す（`LeaveServiceGroup`。テストで確認）
- [x] 失効の実機確認（kind、2026-12-06）: 検証用の通常 SA を `JoinServiceGroup` で入れると pull トークンに `pull` が付き、`LeaveServiceGroup` で外すと許可が空になり、上流の zot は 401 になる。反映は加入・除名とも約 5 秒以内。`clusters remove` の工程そのものは、wl2 を除名する重い作業のため実行していない（`trusted-services` 工程の呼び出しは単体テストで確認）。この Kind の wl2 は、スパイクの SA（`sync-a`）で動いており、`cache-sync` 工程は通していない

## Phase 3: チャートと NetworkPolicy

- [x] キャッシュ zot のチャート（ワークロードクラスタ側、`deploy/helm/registry-cache`）: 設計 4 章の設定、ローカル PVC、readiness（5 秒間隔）。ノードの containerd は NodePort（既定 30501）の `http://127.0.0.1:<nodePort>` で到達する（ノードはクラスタ DNS を引けないため）。テストは `chart_test.go`
- [x] `http.auth.bearer` の cert は既存 Secret（`tokenCertSecretRef`、既定 `zot-token-cert`）をマウントする。Secret の複製の配布とローテーションの整合は Phase 5 の RUNBOOK で扱う
- [x] CiliumNetworkPolicy（`networkPolicy.enabled` のときだけ描画）: キャッシュへの到達元をそのクラスタのノード（`host`・`remote-node`）に絞る（push の緩和）。キャッシュから上流（`world`）と DNS への出口だけ許可する。当初は NetworkPolicy の `ipBlock` だったが、Cilium では他ノードが通らず、Phase 4 で作り直した
- [x] ノードの `hosts.toml` を join 時に配置する（`cli-operator/internal/clusters/join/k3sfiles.go` の `cacheMirrorFile`。k3s ノードの `certs.d/registry.<platform domain>/hosts.toml`、ミラーは `http://127.0.0.1:30501`。他の join のファイルと同じ digest 管理で、初回だけ k3s を再起動する。hosts.toml は containerd が pull ごとに読むため、以降の変更に再起動は本来不要だが、join は一括で扱う。キャッシュ未導入でも接続拒否で上流へ落ちる。`existing` ディストリビューションは join がノードに触れないため、手動配置（Phase 5 の RUNBOOK））

## Phase 4: 実機確認（kind 2 クラスタ）

2026-12-06、wl2 にチャートを入れて確認した（結果は [設計 7 章](../design/zot-pull-through-cache-design.md)）。

- [x] 他クラスタのノード（`world`）経路で、sync・ミラーが通る。出口に token realm のポートが要る。ここで、`retryDelay` 無しで zot が起動しない不具合と、`ipBlock` が他ノードを通さない不具合を見つけて直した。チャートに `upstream.scheme`（dev は平文 HTTP）を追加
- [x] 期限切れトークンが 401 になる（有効期間の直前 200、直後 401）
- [x] 満杯時の 404 で、containerd が上流へ進む（メモリ上 100Mi のボリュームで確認。pull は完了。失敗した sync も上流の帯域を使う）
- [x] BuildKit が push するマニフェストの形式: コード上は `type=oci,tar=false` の OCI レイアウトを `crane push` で送るので OCI マニフェスト。同形式（skopeo の `oci:` レイアウトから `--format oci` で上流へ push）のイメージを、wl2 のキャッシュ経由でダイジェスト指定で取得し、メディアタイプ（`application/vnd.oci.image.manifest.v1+json`）もダイジェストも変わらないことを確認した（2026-12-06）。BuildKit 自体の実ビルドは走らせていない（形式はレイアウトの出力で決まるため）。Docker 形式もダイジェスト指定なら取得できた
- [ ] 帯域の再測定: 2 ノードで実施（上流 1.0 倍、2 台目は 0 バイト）。ノード 3 台以上は wl2 のメモリ（15GB）で不可。3 台以上の条件は未達

## Phase 5: 運用

- [x] RUNBOOK（[RUNBOOK.md](../guides/RUNBOOK.md) の「Pull-through cache on a workload cluster」）: 使用率の監視としきい値（70% で拡張、85% で警報）、拡張手順、満杯時の作り直し、資格情報のローテーション、`registry-controllers` に権限を足すときの確認、`existing` の手動配置
- [~] 容量の初期値: 計算式と仮の既定（50Gi）を決めた。実測（イメージの種類数・層の重複率）は未了で、監視と拡張で補う
- [x] [scalability-design.md](../architecture/scalability-design.md) 4.5 に、実測（上流バイト = 種類数 × サイズ、2 ノードで 1.0 倍）を追記
- [x] OPS-08 / D-4 の状態を更新した（`04-todo.md`、`05-open-questions.md`、`scalability-open-questions.md`）。OPS-08 は filer の外部化・registry のワークロード向けルートが残るので `in_progress`

## 範囲外

- Platform 停止中の新規 Pod 起動（トークン発行の分散。ADR-0142 の残り）
- push の律速、zot 本体の複数化、Helm chart 以外の配布形態
- キャッシュ前段での push メソッドの拒否（必要になったら足す）
