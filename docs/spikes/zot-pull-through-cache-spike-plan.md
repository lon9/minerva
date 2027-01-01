# zot pull-through キャッシュ 実機スパイク計画（帯域目的）

各ワークロードクラスタに置く pull-through キャッシュ（[ADR-0097](../adr/0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)、[scalability-design.md](../architecture/scalability-design.md) 4.5、OPS-08 / D-4）を、実装・ADR化の前に kind で確認する計画。

## 目的と範囲

- **目的は Platform の zot に集まる pull 帯域を減らすこと**。2 クラスタ目以降のノードが同じイメージを繰り返し Platform から取らないようにする
- **範囲外（後回し）**: Platform 停止中の新規 Pod 起動（可用性）。この目的では、トークン発行（`registry-admin` の `/token`、Platform 側）の分散が別途要る。ADR-0142 の残りとして別に扱う
- **範囲外**: push の律速（ビルド成果物の push は Platform に集まるまま）、zot 本体の複数化、Helm chart 化、本番相当の負荷試験
- 設計の前提（変えない）: zot は Platform に 1 か所。Project 単位の認可は ADR-0132（Pod の SA トークン → `registry-admin` が発行する短命 bearer トークン、zot は署名のみ検証、`accessControl` なし）のまま。キャッシュを入れても、あるクラスタのキャッシュから他 Project のイメージが読めてはならない

結果は各項目の「結果」欄に、実施日・バージョン・観測した事実を記入し、失敗時の影響に書いた文書へ反映する。

## 実施順序

| # | 項目 | 依存 | 失敗時に影響する文書 |
|---|---|---|---|
| 1 | ローカル zot の `sync`（onDemand）で上流から取得できるか（上流の認証方式） | なし | ADR-0097, ADR-0073 |
| 2 | キャッシュ zot で他 Project のイメージが拒否されるか（認可の維持） | 1 | ADR-0132 |
| 3 | containerd のミラー（`hosts.toml`）経由で kubelet の pull が通るか（認証の受け渡し） | 1, 2 | ADR-0132 |
| 4 | 帯域削減の実測（複数ノード・同時初回 pull・再 pull） | 3 | scalability-design.md, capacity-estimation.md |
| 5 | タグの上書き・上流での削除の扱い | 1 | ADR-0097 |
| 6 | キャッシュの容量上限と追い出し（ローカルディスク） | 1 | ADR-0097 |
| 7 | キャッシュ停止時のフォールバック（上流への自動切替） | 3 | ADR-0097 |

項目 1〜2 が成立しないと以降の前提が崩れるので先に行う。項目 5〜7 は 3 の後に並行して行える。

## 検証環境

- 既存の Kind stack（`deploy/dev/cluster/`）の Platform zot を上流にする。キャッシュ zot は同じクラスタに別 Deployment として置き、`sync` の上流を Platform zot の Service にする。**クラスタをまたぐ経路そのもの（帯域・遅延）は測らない**。測るのは「上流がキャッシュに何バイト返したか」と、認証・キャッシュの意味論
- wl2 は重いので起動しない（必要になった時だけ）。複数ノードの再 pull は、Kind のノードを 2〜3 台にするか、ノード上の containerd の画像を `ctr` で消して再現する
- スクリプトは `scripts/spike/zot-pull-through/` に置く（再現可能な形で）
- 上流のバイト数は、Platform zot のアクセスログ（blob GET の応答サイズ）か、zot の `/metrics` で数える。キャッシュ側のストレージは**ローカルディスク**（`emptyDir` または PVC）。Platform の S3 に置くと、書き込みが Platform に戻って帯域を節約できない

## 1. onDemand sync と上流の認証

- **問い**: zot の `sync` 拡張（`onDemand: true`）で、クライアントが未取得のイメージを要求したとき、上流の Platform zot から取得して保存・返却できるか。上流は bearer 認証（`registry-admin` の `/token`）なので、sync が使う資格情報で上流のトークンを取れるか
- **手順**:
  1. キャッシュ zot の設定に `extensions.sync`（`registries[].urls` = 上流、`onDemand: true`、`content` で `<project_id>/<repo>` を許可、`credentialsFile`）を入れる
  2. 上流のトークンエンドポイントが sync の資格情報（Basic）で、どの scope のトークンを返すかを確認する。現行の `registry-admin` に Basic で pull トークンを返す経路があるか調べ、無ければ最小の検証用経路（スパイク用、本線には入れない）で代用する
  3. 未取得のイメージをキャッシュ zot に `skopeo` / `crane` で pull し、上流の blob GET が増えること、2 回目の pull では増えないことを確認する
- **成功条件**: 初回 pull で上流から取得され、2 回目は上流へのリクエストが 0（manifest の HEAD 以外）。取得したイメージのダイジェストが上流と一致する
- **失敗時の影響**: sync の認証が bearer 上流に使えない場合は、別方式（`distribution/distribution` の proxy モード、薄い自作プロキシ）を比較し、ADR-0097 に追記する
- **記録すること**: sync の資格情報が必要とする権限の広さ（クラスタ単位の「全 Project 読み取り」になるか）。これは ADR-0132 が避けた形なので、**成立しても、この資格情報の置き場所・権限・ローテーションを論点として ADR に書く**
- **結果**（2026-12-05、zot v2.1.21、Kind の Platform zot を上流、スクリプトは `scripts/spike/zot-pull-through/`）: **成立**
  - `extensions.sync`（`onDemand: true`）は、bearer 上流（`registry-admin` の `/token`）に対して、`credentialsFile` の Basic 資格情報（IAM の ServiceAccount の `client_id` / `client_secret`）で取得できた。`registry-admin` に手を入れずに通る（スパイク専用の検証経路は不要）
  - 初回 pull の上流 blob GET は 2 回・2.2MB（busybox の層 + config）、2 回目は 0 回。ダイジェストは上流と一致（`sha256:b7f3d86d…`）
  - on-demand sync は、**マニフェストを要求した時点でイメージの全 blob を取得する**（blob 要求ごとではない）。`skopeo inspect` だけでも全層が上流から落ちる
  - `credentialsFile` のキーは `host:port`（スキームなし）。`http://host:port` と書くと資格情報が当たらず、匿名扱いで 401 になる
  - **sync 資格情報の権限の広さ**: 専用の ServiceAccount に `registry.repositories.puller` を Project A にだけ束縛すると、A は取れ、B（別 Project）は上流が拒否して取れない（cache のログは `unauthorized access`）。つまり sync の到達範囲は、その SA の RoleBinding と同じ。Project をまたぐ「全 Project 読み取り」の権限は IAM に無く、`CheckPermission` は Project ごと。クラスタ単位のキャッシュに全 Project を載せるなら、(a) 全 Project に puller の RoleBinding を作る（Project 作成のたびに増える）、(b) `registry-admin` に sync 専用の経路（Project 横断の pull だけを許すプラットフォーム権限）を足す、のどちらかが要る。**ADR に書く論点**: この資格情報の置き場所（キャッシュ zot の Secret）、権限、ローテーション。資格情報が漏れると、そのクラスタのキャッシュ経由でなく**上流へ直接**、全 Project の読み取りができる点が ADR-0132 の「ノードの漏洩は、その Pod の Project に限る」より弱い
  - **未確認（項目 5 で確認）**: 2 回目の pull 中も上流にマニフェスト GET が来ていた（自分のダイジェスト確認と混ざっていて切り分けていない）。キャッシュがタグ解決のたびに上流へ問い合わせるなら、上流停止中はタグ指定の pull が失敗する可能性があり、項目 7 に響く
  - 環境メモ: Kind 内では、Pod からノードの NodePort（zot の 401 が示す realm）への経路が Cilium の `world` 許可に当たらないため、スパイク専用の CiliumNetworkPolicy（`spike-netpol.yaml`）を足した。実際のクロスクラスタ経路（他クラスタのノード = `world`）では要らない見込み

## 2. 認可の維持

- **問い**: キャッシュ zot が受け取る Pod 由来の短命トークン（`registry-admin` 発行、署名のみ検証）で、他 Project のリポジトリの pull を拒否できるか。**キャッシュに載っているイメージでも拒否されるか**
- **手順**:
  1. キャッシュ zot にも上流と同じ `http.auth.bearer`（同じ cert）を設定する
  2. Project A のイメージをキャッシュさせた後、Project B のトークン（A のリポジトリの scope なし）で A のイメージを pull する
  3. scope なしのトークン、期限切れトークン、`push` を含むトークン（push は拒否されること）も試す
  4. 認可の前後どちらで sync が走るか（拒否されるリクエストで上流への取得が起きないか）をログで確認する
- **成功条件**: 他 Project のトークンでは、キャッシュの有無にかかわらず 401/403。拒否されたリクエストで上流への取得が走らない
- **失敗時の影響**: キャッシュ層で認可を維持できないなら、ADR-0132 の前提（Project 単位の分離）と両立しない。その場合は pull-through を見送るか、認可をキャッシュの前段に置く設計に変える
- **結果**（2026-12-05、`02-authz.sh`、キャッシュ zot に上流と同じ `http.auth.bearer` と同じ cert）: **成立**
  - `registry-admin` の `/token` は、権限の無い scope に対しても**トークンを返す**（`access` が空）。拒否はキャッシュ zot が行う
  - 結果: A のトークン + キャッシュ済み A のイメージ → 200 / トークンなし → 401 / B の SA が A の scope を要求 → 401 / B 自身の scope のトークンで A のイメージ → 401 / scope なし → 401 / 署名を 1 文字改ざん → 401 / pull だけのトークンでの blob upload 開始 → 401
  - **拒否されたリクエストで上流への取得は走らない**: キャッシュにまだ無いリポジトリに B のトークンで 2 回要求 → 401 が 2 回、キャッシュの sync 試行 0 回、上流へのリクエスト 0 回。同じリポジトリを A のトークンで要求すると 200 になり、上流へ 5 リクエスト（認可は sync より前）
  - 期限切れトークンは未試験（署名改ざんと同じ検証経路。TTL を待つ試験は省略）
  - **注意（所見）**: `push` を含むトークン（A の publisher）で、キャッシュへの blob upload 開始が **202 で通る**。キャッシュ zot は読み取り専用にならず、push を受けてしまう。ワークロードクラスタのノードが持つのは pull 専用トークン（ADR-0132）なので、通常の経路からは起きないが、publisher の資格情報を持つ者がキャッシュにだけ書き込める。`accessControl` なしの署名検証だけという ADR-0132 の構成の限界。対処案（NetworkPolicy でキャッシュへの書き込み元を絞る、キャッシュの前段で push のメソッドを拒否する）は ADR で決める

## 3. containerd ミラー経由の pull と認証の受け渡し

- **問い**: ノードの containerd に `hosts.toml`（上流ホストに対するミラー = キャッシュ zot）を置いたとき、kubelet の credential provider（`deploy/dev/cluster/credential-provider.sh`）が返す短命トークンがミラーにも渡るか。Pod のイメージ参照（公開ホスト名）を変えずに済むか
- **手順**:
  1. Kind ノードに `/etc/containerd/certs.d/<registry host>/hosts.toml` を置く（`server` = 上流、`[host."<cache>"]` に `capabilities = ["pull", "resolve"]`）
  2. 既存の credential provider のまま、Pod を作成して pull させ、キャッシュ zot のログに Pod のトークンでのリクエストが来ること、上流には直接来ないことを確認する
  3. トークンが渡らない場合の挙動（401 → 上流へフォールバックするか、pull 失敗か）を確認する
- **成功条件**: Pod のイメージ参照を変えずに、pull が `ImagePullBackOff` なしで通り、blob がキャッシュから配られる
- **失敗時の影響**: ミラーに認証が渡らないなら、イメージ参照をキャッシュのホスト名に書き換える（Orchestrator が組み立てる）か、credential provider がミラー用の資格情報も返す必要がある。ADR-0132 の credential provider の設計に追記する
- **結果**（2026-12-05、containerd のバージョンは Kind ノード同梱、`03-mirror.sh`）: **成立**
  - 構成: Project A に Environment を作り（`env-<id>` の Namespace を手で作成、Pod は PSS restricted + `runtimeClassName: gvisor`）、ノードの `certs.d/zot.registry.svc.cluster.local:5000/hosts.toml` を `server` = 上流、`[host]` = キャッシュ zot（`pull`, `resolve`）に差し替えた。**Pod のイメージ参照（`zot.registry.svc.cluster.local:5000/<project>/<repo>@sha256:…`）は変えていない。credential provider も既存のまま**
  - 認証は渡る: キャッシュのログは、マニフェストへ 401（チャレンジ）→ 200 の順で、kubelet の credential provider の Pod トークンがミラーにも使われている。pull は `ImagePullBackOff` なしで成功（`hello`、420ms）
  - blob はキャッシュから配られる: ノードに無い新規イメージで、blob GET（config + layer）とマニフェスト GET がキャッシュに来た。キャッシュ未取得だったので、キャッシュが上流から取得（上流の blob GET 2 回・約 3KB、送信元はキャッシュ Pod の IP のみ）。ノードの containerd から上流への直接の取得は無い
  - **ミラーが 401 を返すと containerd は `server`（上流）へ直接取りに行く**: A の Environment の Pod で B のイメージ（`imagePullPolicy: Always`）を指定すると、キャッシュが `HEAD 401` を 5 回返し、上流にもノード側のアドレスから `HEAD 401` が 5 回来て、`ErrImagePull` になった。認可は両方で維持される。ただしこの迂回経路があるので、**キャッシュを通さず上流に直接行ける経路は、ノードから上流へ到達できる限り残る**（帯域目的では、キャッシュが落ちたときに上流へ落ちるので歓迎。項目 7 の前提になる）
  - **罠**: 取得済みの層は containerd の snapshot に残るため、イメージ参照と blob を消しただけでは再取得（= キャッシュへの blob GET）は起きない。検証は「ノードで一度も pull していないイメージ」で行う（マニフェストの HEAD だけがキャッシュに来る）。項目 4 の (c)「ノードのイメージを消して再 pull」は、この点を踏まえて snapshot まで消すか、別イメージを使う
  - **環境の事故（記録）**: 検証中に `ctr content rm` を全 blob に実行したところ、参照されている他イメージの blob まで消え、Kind の worker の containerd が空になった。公開イメージ 85 件は `ctr images pull`、`ghcr.io/minerva/*` 35 件は `kind load docker-image`、壊れた `import-*` の別名 43 件は `ctr images rm` で復旧した（Pod 78 件は Running のまま）。**`ctr content rm` は参照を確認しない。消すのは対象イメージのマニフェスト・config・layer の digest だけにする**（`03-mirror.sh` はそうしている）
  - 後片付け: `hosts.toml` は元に戻した。Project A の Environment `dev`（`1408366e-6575-4520-8226-cbf2146d975e`）と `env-<id>` の Namespace は項目 4 以降で使うので残してある

## 4. 帯域削減の実測

- **問い**: 同じイメージを N ノードが pull したとき、上流が返すバイト数はイメージ 1 つ分に収まるか。複数ノードが同時に初回 pull したとき、上流への取得は 1 回に集約されるか（stampede）
- **手順**: 100〜500MiB 程度のイメージ（複数層）を用意し、(a) 全ノード同時の初回 pull、(b) 1 ノードずつ順に pull、(c) ノードのイメージを消して再 pull、の 3 つで、上流の応答バイト数とキャッシュの応答バイト数を記録する。キャッシュなしの場合（N × サイズ）と比べる
- **成功条件**: (b)(c) で上流の応答バイトがほぼ 0。(a) の上流バイトがサイズの 1〜2 倍に収まる。(a) で上流への同時取得が層ごとに複数起きる場合は、その倍率を記録する
- **失敗時の影響**: 同時初回で上流への取得が N 倍になるなら、効果は再 pull のみとなる。scalability-design.md の「帯域の見積り」の前提を直す
- **結果**（2026-12-05、zot v2.1.21、`04a-push-images.sh` / `04-bandwidth.sh`）: **成立**。イメージは 64MiB × 3 層の乱数層（圧縮されない、約 194MiB、イメージごとに内容が別）。測定は上流・キャッシュそれぞれの zot の blob GET 応答（`bodySize`）の合計
  - 検証の限界: Kind は 2 ノード（worker と control-plane）なので、ノード同時 pull の N は 2。キャッシュでの同時集約は S1 の 4 クライアントで補った。ノード間の帯域・遅延は測っていない（上流とキャッシュは同じクラスタ内）

  | シナリオ | 上流の blob GET | キャッシュの blob GET |
  |---|---|---|
  | S1 キャッシュが空のイメージを 4 クライアントが同時に pull | 6 回・194.3MiB（= 1.0 倍） | 20 回・777MiB（4 クライアントに 194MiB ずつ） |
  | S1 続けて 5 人目 | 0 回 | 5 回・194MiB |
  | S2 2 ノードが空のイメージを同時に pull（containerd ミラー経由） | 5 回・194.3MiB（= 1.0 倍） | 8 回・384MiB（2 ノードに 192MiB ずつ） |
  | S3a 1 ノード目の初回 pull | 6 回・194.3MiB | 4 回・192MiB |
  | S3b 2 ノード目の pull（キャッシュ済み） | **0** | 4 回・192MiB |
  | S3c 1 ノード目で `crictl rmi` した後の再 pull | **0** | 4 回・192MiB |

  - **同時初回でも上流への取得は 1 回に集約された**（S1: 4 クライアント、S2: 2 ノード、いずれも 1.0 倍）。キャッシュなしなら N × 194MiB。上流へ GET が層ごとに複数起きる倍率は観測されなかった。S1・S3a の上流 GET が 6 回（blob は config + 層 3 つ + busybox 層 = 5）で 1 回多い理由は未調査（バイト数は 1.0 倍のまま。重複 GET があっても帯域には響いていない）
  - pull 時間（参考。Kind 内、gVisor Pod の起動を含む）: 初回（キャッシュが上流から取得しながら配る）27.8〜46.4 秒 / キャッシュ済みの別ノード 12.4 秒 / 同ノードの再 pull 6.3 秒
  - **成功条件を満たす**: (b)(c) の上流バイトは 0、(a) は 1.0 倍。ADR に使う数字: **上流が配るバイトは「イメージの種類数 × サイズ」になり、ノード数・再 pull 回数に依存しなくなる**（キャッシュの追い出し・タグ更新が無い前提。項目 5・6 で崩れる条件を確認する）
  - **罠（3 の罠の補足）**: ノード側でイメージを消して再取得を起こすには `crictl rmi`（kubelet 経由の同期削除）を使う。`ctr images rm --sync` では、unpack 済みの層が snapshot として残るので、再 pull がキャッシュへ blob GET を一切出さず 1.6 秒で終わる（結果が「上流 0」になるが、キャッシュ経由の再配布を測れていない）。また containerd は unpack 後に圧縮層の blob を content store から捨てる（`ctr content ls` に config だけ残る）ので、`content rm` で消す対象も無い
  - **環境の事情（記録）**: 2 ノード目（control-plane）からは、上流 zot の ClusterIP と token の NodePort へ届かなかった（containerd が 30 秒ごとに `i/o timeout` で `trying next host` → `fetch failed`、Pod は `ImagePullBackOff`）。Kind stack の NetworkPolicy が「zot と同じノードの kubelet（entity host）」か「`world`」しか想定していないため。スパイク専用の CiliumNetworkPolicy（`spike-netpol.yaml` の `spike-nodes-to-zot` / `spike-nodes-to-token`）で `host` / `remote-node` を許可して解消した。実際のクロスクラスタ経路（他クラスタのノード = `world`）では要らない見込み（項目 1 の環境メモと同じ扱い）

## 5. タグの上書きと上流での削除

- **問い**: タグ指定の pull で、上流で同じタグが別ダイジェストに更新されたとき、キャッシュは新しいイメージを返すか、古いものを返し続けるか。上流で削除（GC を含む）したイメージはキャッシュに残るか
- **手順**: タグ `v1` を push → pull（キャッシュ）→ 同じタグを別イメージで push → 再 pull、でダイジェストを比較する。上流でリポジトリ／タグを削除した後、キャッシュから pull できるか確認する
- **成功条件**: 結果を事実として記録する（どちらでも設計に反映できる）。Minerva のデプロイはダイジェスト固定（Build Pod がダイジェストを解決する、ADR-0087/0088）が前提なので、ダイジェスト指定の pull が常に正しいことを確認する
- **失敗時の影響**: タグが古いまま返るなら、タグ指定の pull は使わない前提を ADR に明記する。削除済みイメージが残るなら、リソース削除のカスケード設計（Project 削除時のイメージ）と整合させる必要がある（削除済み Project のイメージが他クラスタのキャッシュに残る）
- **結果**（2026-12-05、zot v2.1.21、`05-tags.sh` / `05b-delete.sh` / `05c-digest-gc.sh`）: **成立（設計に効く条件が 3 つ）**
  - **タグは上流に追従する**: キャッシュはタグ指定のマニフェスト GET のたびに上流へ問い合わせる（上流でタグを別イメージに上書きした直後の pull が新しいダイジェストを返した）。ダイジェスト指定は常に正しい（内容アドレス）
  - **条件 1: タグ pull でマニフェストが変換され、ダイジェストが変わる**: 上流が Docker schema2 のとき、キャッシュにタグで要求するとキャッシュは **OCI に変換して保存・返す**（上流 `sha256:c316…` に対してキャッシュ `sha256:4b43…`）。OCI で push したイメージは変換されず一致する。ダイジェスト指定の pull は上流のまま取れる。Minerva はダイジェスト固定の deploy なので影響しないが、**タグで pull する経路（開発者の手元など）ではダイジェストが上流と一致しない**。Build Pod（BuildKit）がどの形式で push するかは未確認なので、ADR に「キャッシュ経由はダイジェスト指定のみ」と書き、形式を確認する
  - **条件 2: ダイジェストだけで pull したイメージ（= Minerva の deploy 経路）はキャッシュの GC で消える**: キャッシュは既定の GC（`gc: true`）だと、タグの無いマニフェストを `removed untagged manifest` として削除し（本検証は `gcDelay` 1 分、既定は 1 時間）、次の pull で上流から再取得する（上流の blob GET が 2 → 4 に増えた）。帯域の削減（項目 4）が時間とともに失われる。`storage.retention` に `deleteUntagged: false` のポリシー（`keepTags` は `.*`）を入れると、同じ手順で再取得は起きなかった（blob GET 2 のまま）。**キャッシュ zot の設定に必須**。ただし項目 6 の追い出しと引き換えになる（下記）
  - **上流での削除はキャッシュに伝わらない**: 上流でマニフェストを削除（zot 直、認証なしの使い捨て上流、202）して上流が 404 を返しても、キャッシュはタグ・ダイジェストとも 200 で返し続けた（上流が 404 のときタグを引き直してもキャッシュを消さない）。削除済み Project のイメージは、他クラスタのキャッシュに残る。読めるのはその Project の puller のトークンを持つ者だけ（項目 2）で、Project ID が再利用されないなら（未確認）、**認可上の穴ではなく容量の問題**（項目 6 の追い出しで消える）
  - 検証の限界: Platform の `registry-admin` が発行するトークンの `access` に `delete` は付かない（削除は `registry-admin` が内部で署名する別トークン、`ZotClient.DeleteTag`）。そのため削除は、認証なしの使い捨て zot 2 台（上流 + キャッシュ）で確認した。bearer 認証と削除の組み合わせは測っていない

## 6. キャッシュの容量上限と追い出し

- **問い**: キャッシュのディスク使用量を上限で抑え、古いイメージを追い出せるか（`sync` の `retention`、zot の GC）。上限に達したとき pull は失敗するか、追い出して成功するか
- **手順**: 小さいボリューム（1GiB）にキャッシュを置き、上限を超える量のイメージを順に pull する。zot の retention / GC の設定で、追い出しの単位と時期を確認する
- **成功条件**: ディスクが満杯になっても pull が成功し続ける（または、失敗する条件が明確で、設定で避けられる）
- **失敗時の影響**: 追い出しができないなら、容量管理（PVC のサイズと拡張）が運用項目として増える。RUNBOOK に書く
- **結果**（2026-12-05、`06-capacity.sh`、キャッシュを 300Mi の tmpfs に置き、約 100MiB のイメージ 4 つ（同一リポジトリのタグ t1〜t4）を順に pull）: **成立せず（容量管理は運用項目になる）**
  - **zot に容量（バイト）ベースの追い出しは無い**。満杯になると、sync は `no space left on device` で失敗し、クライアントは **`MANIFEST_UNKNOWN`（404）** を受ける（5xx ではない）。containerd はこの 404 でミラーの次の host（上流）へ進むと見込む（401 で上流へ進むことは項目 3 で確認。404 の経路は未確認）。キャッシュは満杯のまま回復しない（`retention` なし）
  - **追い出しは時間・参照ベースの `retention` のみ**: `keepTags` の `pulledWithin: "1m"` と `deleteUntagged: true` の組み合わせで、最後に pull されてから 1 分を過ぎたタグが消え、空いた領域で次のタグ（t3）が通った。`mostRecentlyPulledCount: 1` だけだと、最後に pull したタグが残るので、新しいタグの取得が満杯で失敗し続け、入れ替わらない。ディスクの空きを見て消す機構は無い
  - **項目 5 の条件 2 と衝突する**: `deleteUntagged: true`（追い出しに必要）だと、タグが無いダイジェスト指定のイメージ（Minerva の deploy 経路）も消える。`deleteUntagged: false` だと、タグを消しても manifest が残るので領域が戻らない（t3 以降が失敗し続けた）。**ダイジェスト指定のイメージを保持しつつ、古いものだけ追い出す設定は zot の標準機能では作れなかった**。初期値は、(a) 十分大きいボリュームと `deleteUntagged: false` で追い出さず、満杯を監視・拡張する運用、(b) 定期的にキャッシュを空にする（PVC を作り直す。再取得は上流の帯域になる）、のどちらか。ADR で決める
  - 満杯時は失敗しても上流へ落ちるので pull は止まらない見込みだが、帯域の削減は失われる。RUNBOOK に、キャッシュの使用率の監視と拡張手順を書く

## 7. キャッシュ停止時のフォールバック

- **問い**: キャッシュ zot が停止・応答なしのとき、ミラーのフォールバックで上流から取得できるか。応答が遅い（ハング）場合のタイムアウトは許容範囲か
- **手順**: キャッシュの Pod を削除／NetworkPolicy で遮断／応答を遅延させ、新しい Pod の pull 時間と成否を記録する
- **成功条件**: キャッシュ停止時も pull が成功する（上流に落ちる）。ハング時の追加遅延の上限を記録する
- **失敗時の影響**: フォールバックしないなら、キャッシュが新たな単一障害点になる。ADR-0142 の前提（ノードにイメージがある限り再起動は成功）を悪化させない構成にする必要がある
- **結果**（2026-12-05、`07-fallback.sh`、Kind の worker ノード、containerd のミラー経由、Pod は gVisor）: **成立（上流へ自動で落ちる。ハング時は約 90 秒の遅延）**
  - **キャッシュ停止（Deployment を 0 にする）**: ノードに無いイメージの Pod が **4.8 秒で Running**（ミラーに繋げず、containerd が `server`（上流）へ進んだ）。`ImagePullBackOff` なし
  - **ハング（ミラーのアドレスが応答しない。到達不能な IP）**: **86.5 秒**で Running（containerd の接続タイムアウトが 30 秒前後、ミラー上の要求ごとに繰り返してから上流へ落ちた）。Pod の起動が約 1.5 分遅れる。Cilium の drop ポリシーで「応答なし」を作ろうとしたが、ノード自身から同じノード上の Pod へのパケットは常に許可されるので再現できなかった（実クラスタでは、キャッシュが別ノードにあるか、ノード全体が止まった場合に当たる）
  - **上流の停止（キャッシュは生きている）**: キャッシュ済みのイメージを**ダイジェスト指定**で pull すると即座に 200（15ms）、blob も 200。**タグ指定**だと、上流への問い合わせに失敗するまで **30 秒**待ってから、キャッシュ済みのイメージを 200 で返す（項目 1 の「未確認」の答え: タグ解決のたびに上流へ問い合わせ、失敗したらキャッシュに落ちる）。キャッシュにまだ無いイメージは 30 秒後に 404。**Minerva の deploy はダイジェスト指定なので、上流（Platform）が止まっても、キャッシュ済みのイメージの Pod は遅延なしに起動できる**（ADR-0142 の可用性の部分的な改善。トークンの発行が Platform の `registry-admin` にある限り、この経路は成立しない点は範囲外のまま）
  - **ADR に使う結論**: キャッシュは単一障害点にならない。ただし、キャッシュ停止（接続拒否）は即時に、キャッシュのハングは約 90 秒の遅延で上流へ落ちる。ハングの遅延を縮めるなら、`hosts.toml` の `[host]` に `timeout` 系の設定は無いので、containerd 側の設定ではなくキャッシュの liveness / readiness で早く落とす（Service から外す）方が効く

## スパイク後に決めること

- sync / プロキシ方式の選択と、上流への資格情報の権限・置き場所
- キャッシュを通すクラスタ内の経路（containerd ミラー、またはイメージ参照の書き換え）
- キャッシュのストレージ種別・容量の初期値
- ADR-0097 への追記（または新規 ADR）と、OPS-08 の実施時期の判断（2 クラスタ目の前に入れるか）

→ 決定は [ADR-0151](../adr/0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)（accepted）、設計は [zot-pull-through-cache-design.md](../design/zot-pull-through-cache-design.md)、TODO は [zot-pull-through-cache-implementation-todo.md](../todo/zot-pull-through-cache-implementation-todo.md)。

## 実装後の実機確認（2026-12-06）

チャート（`deploy/helm/registry-cache`）を kind の wl2 に入れ、Platform の zot（NodePort 30500 / token 30103）を上流にして確認した。結果と、見つかった不具合（`retryDelay` 無しで起動しない、NetworkPolicy の `ipBlock` が他ノードを通さない）は [設計 7 章](../design/zot-pull-through-cache-design.md) に書いた。
