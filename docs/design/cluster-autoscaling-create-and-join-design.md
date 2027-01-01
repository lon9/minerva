# ワークロードクラスタの自動スケールと作成 設計: 6章 作成と接続

[cluster-autoscaling-design.md](cluster-autoscaling-design.md) の6章を分けたもの（約950行のため）。章・節番号（6.1〜6.9）は元のまま。他の章（容量のモデル、クラスタの状態、検知と通知、ノードの自動増減、セキュリティ、失敗と対応、未決事項）は本体を参照する。

進捗: [cluster-autoscaling-implementation-todo](../todo/cluster-autoscaling-implementation-todo.md)

## 6. 作成と接続

### 6.1 段階

| 段階 | 変更する対象 | 失敗したとき |
|---|---|---|
| `preflight` | なし | 不足を一覧で示す |
| `create` | 新しいマシン | 再実行で続きから進める |
| `join` | 新しいクラスタ、Platform、既存のクラスタ、ネットワーク | 再実行で続きから進める。Platformのrolloutの戻し方はRUNBOOKに書く |
| `verify` | 検査用のリソース（後で消す）、検査の記録 | 不合格の項目を示す。状態は`STANDBY`のまま |
| `activate` | クラスタの状態 | 状態は変わらない |

各工程は、手元の進捗の記録ではなく、対象の実際の状態を見て、済んでいるかを判断する。別の端末やCIから再実行できるようにするためである。

### 6.2 設定ファイル

クラスタごとに1ファイルにする（2026-11-29に確定、ADR-0147の更新）。読み込みと検証は`cli-operator/internal/clusterconfig`の`Load`で、このファイルを使うコマンドは`preflight`（6.7）、`record-connection`、`verify`（6.4、一部）、`join`（6.3、一部）である。

```yaml
id: w3                       # DNS-1035のラベル
arch: amd64                  # amd64 | arm64
domain: example.com          # テナントのホスト名は *.w3.apps.example.com
distribution: k3s            # k3s（createの対象） | existing
publicAddresses: [192.0.2.10]   # このクラスタの全ノードの公開IPアドレス。無ければ none
nodes:                       # k3sの場合。全ノードを書く
  - host: 192.0.2.10
    role: server             # server（既定） | agent
    sshUser: ubuntu
    sshKeyFile: ~/.ssh/minerva
kubeconfigFile: ~/.kube/w3   # 接続先の管理者のkubeconfig（k3sでも必須）
apiServerURL: https://api-w3.example.com:6443  # Platformから接続先のapiserverに接続するURL（必須）
platform:
  kubeconfigFile: ~/.kube/platform
  domain: example.com        # クラスタがPlatformに接続するドメイン（api.、registry.、workload.など）
  apiServerURL: https://api-platform.example.com:6443  # k3sの場合だけ。接続先のapiserverがPlatformの鍵を読むURL
  publicAddresses: [198.51.100.1]  # Platformの全ノードの公開IPアドレス。無ければ none
  # 専用クラスタを分けた構成だけ（[分離構成の設計](cluster-join-dedicated-data-clusters-design.md)）。省略は Platform が持つ
  # storage:                 # ADR-0149。s3. はそのクラスタの公開の入口だけになる
  #   publicAddresses: [198.51.100.20]
  # nats:                    # ADR-0150。nats. はそのクラスタになる
  #   publicAddresses: [198.51.100.30]
  #   kubeconfigFile: ~/.kube/nats  # join が NetworkPolicy を変える
valuesDir: ~/minerva-values  # 全クラスタ分の、共有するhelmfileの値ディレクトリ（正）
secrets:                     # 値は書かず、参照（file:<path> か env:<名前>）にする
  dnsToken: file:~/.config/minerva/dns.token
  registryPullToken: file:~/.config/minerva/pull.token   # 非公開のイメージを使う場合だけ
  alertmanagerWebhook: file:~/.config/minerva/webhook.url  # このクラスタのアラートの通知先（DiscordかSlack）
acme:                        # このクラスタの証明書の発行者が使うACMEのアカウント
  email: ops@example.com
  # server: https://acme-staging-v02.api.letsencrypt.org/directory  # 省略するとLet's Encryptの本番
capacity:                    # 省略すると既定値。登録時の初期値にだけ使う
  placementUnits: 40000
  capacityUnits: 50000
  functionPlacement: 2400
  functionCapacity: 3000
credentialProviderFile: ./registry-credential-provider  # k3sの場合だけ。ノードのarch向けにビルドしたもの
registry:                    # k3sで、registryPullTokenを指定する場合だけ
  host: ghcr.io
  username: example
networkAdmission:            # 環境ごとの手順
  mode: manual               # manual（必要な許可を表示して待つ） | hook
  # hook: ./open-network.sh  # mode: hook の場合だけ。実行ファイル（渡し方は6.3）
```

`Load`は何も変更せず、見つけた不備をすべて返す。

- 未知の項目、2つ目のYAML文書、空のファイルは拒否する。
- 相対パスは設定ファイルのディレクトリを基準にし、先頭の`~/`はホームディレクトリにする。返す値は絶対パスである。
- `kubeconfigFile`は、どちらの`distribution`でも必須である（2026-11-30、ADR-0147の更新）。
- `distribution: k3s`は、`nodes`、`platform.apiServerURL`、`credentialProviderFile`が必須である。`existing`は、これらと`registry`を指定できない。
- `nodes[].role`は`server`（省略時）か`agent`で、`server`が1台以上要る。同じ`host`は2回書けない。
- `credentialProviderFile`は、`cmd/registry-credential-provider`をビルドした実行ファイルである。Linuxの実行形式（ELF）で、archが`arch`と一致することを確かめる。版は確かめられないので、導入するPlatformに合う版を用意するのは利用者の作業である。
- `registry`は、`secrets.registryPullToken`がある場合に必須で、無い場合は指定できない。`host`はホスト名と任意のポートである。
- SSH鍵、kubeconfig、`file:`の秘密は、他のユーザーが読み書きできる権限だと拒否する。秘密は、その時点で解決できることを確かめる。秘密の項目が参照の形でない場合のエラーには、書かれた値を出さない（秘密を直接書いた可能性があるため）。
- 各線は、負の値と、同じファイルの中で配置の線が予約の線を超える指定を拒否する。省略した線の既定値との大小は、登録時にProject Serviceが確かめる。
- `apiServerURL`は必須で、`https`のホストと任意のポートだけを書く（パス、末尾の`/`、クエリ、資格情報は拒否する。2026-11-29に追加、ADR-0147の更新）。実行する端末が使うURLとは違いうる。登録の`api_server_url`と、JWKSのURL（`<apiServerURL>/openid/v1/jwks`）になる。apiserverの証明書がこのホストを含むことと、Platformから到達できることは、利用者の作業で、`join`は実行する端末からは確かめられない。
- `acme.email`と`secrets.alertmanagerWebhook`は必須である。`acme.email`はメールアドレスの形、`acme.server`は`https`のURLに限る（どちらもマニフェストにそのまま書くので、使える文字を絞る）。DNS-01の発行者は、今の手順と同じくCloudflareだけである（2026-11-29に追加、ADR-0147の更新）。
- `id`の`default`（同梱のクラスタ）は指定できない。`base`、`shared`、`platform`も、値ディレクトリの中の名前（6.3）と重なるので指定できない。
- `publicAddresses`と`platform.publicAddresses`は必須で、IPアドレスの一覧か`none`を書く（2026-11-29に追加）。省略と空の一覧は拒否する。テナントのPodが送れる、またはクラスタの通信の送信元になる公開アドレスを、漏れなく書く（NATの出口を含む）。プライベート、100.64.0.0/10、ループバック、リンクローカルのアドレスは拒否する（orchestratorは、拒否する範囲の中への制限を受け付けない。許可を足すと、その範囲が開くためである）。書いた一覧が実際のアドレスと合っているかは、確かめない。
- トップレベルの`domain`はテナントのホスト名のドメインで、`platform.domain`はPlatformのドメインである（2026-11-29に追加）。同じ値でも読み込みは拒否しない。ただし、PSLの登録が無い場合は、アプリ用に専用の登録ドメインを使うので、`domain`と`platform.domain`は別の登録ドメインにする。名前が違うだけでは足りない（`tenant.example.com`と`platform.example.com`は、`example.com`を共有する）。上の例の値は、この条件を満たさない（8.1）。

### 6.3 `join`の工程（案）

この節は約420行のため [cluster-autoscaling-join-design.md](cluster-autoscaling-join-design.md) に移した。工程1〜9、Kind・k3sでの確認、`create`、SEC-018 の対応が入っている。

### 6.4 `verify`の検査項目

`minerva-operator clusters verify -f <設定ファイル>`は、下の表の分類を検査する（2026-11-29に実装）。**全部の検査が`PASS`の場合だけ、合格を登録情報に記録する**（`RecordClusterVerification`）。1つでも`FAIL`か`SKIP`があれば、何も記録せずに失敗で終わる。Podを動かす検査は`--probe-image`が無いと`SKIP`になるので、記録には指定が要る。記録する`connection_fingerprint`は、検査の**前**に`ListClusters`で読んだ値である。検査の間に接続の項目が変わると、記録は`FAILED_PRECONDITION`になる。到達は`--wait`（既定3分）の間、10秒ごとに確かめる。確認（Kind、「構成」を足す前）: `wl2`の停止中は9サービスのPodをすべて挙げて不合格になり、起動中は2項目に合格して「未完了」で終わった。登録情報は変わらなかった。

- **受け入れ検査に含めないもの（2026-11-29に利用者が選択、ADR-0147の更新）:** Bindingを使うWorkload Identityの交換と、テナントのイメージをPod自身のトークンで取得すること。どちらもそのクラスタに配置されたProjectが要るので、`activate`の後に確かめる（RUNBOOK）。コンポーネントのイメージの取得は、「構成」のrolloutの確認に含まれる。ただし、ノードにイメージが残っていれば、今も取得できることは分からない。
- **全部の検査が実際のクラスタで合格し、記録されたことは、まだ確認していない。** 記録の判定とコマンドの失敗は単体テストで確認した。実機で確認したのは、検査を個別に実行した結果である。
- **コマンドの通しの実行（Kind、2026-11-30）:** `join`で入れていない`wl2`に対して`verify --probe-image`を実行した。11項目が合格し、`to-platform`の2項目と`storage-ingress.entrance`は、開発スタックの構成のために不合格になった。何も記録されず、目印の付いたNamespaceは残らなかった。下の各分類の「一時的なテストから」の確認は、実装した時点のものである。内訳は実装TODOに書いた。

**「構成」（2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkComposition`。何も変更しない。接続先は設定ファイルの`kubeconfigFile`で読む。`distribution`によらず同じである（2026-11-30に`k3s`の除外を外した。`k3s`のクラスタでは確かめていない）。

| 項目 | 確認すること |
|---|---|
| `composition.cluster` | kubeconfigの接続先のissuerが、登録のissuerと一致する。違うクラスタのkubeconfigだと、そのクラスタの構成で合格してしまうためである。一致しなければ、残りの3項目は読まずに不合格にする。登録が合格していない場合も同じ |
| `composition.nodes` | ノードが1つ以上あり、すべてReadyで、アーキテクチャが**登録の**`arch`と一致する（`preflight`の`cluster.nodes`と同じ判定） |
| `composition.crds` | 必要なCRDがあり、`Established`である。一覧は、`paas.dev`の全CRDと、`workload-rbac`が権限を与える他のカスタムリソースである。テストが、`paas-crds`のchartと、`workload-rbac`の描画の結果と突き合わせる |
| `composition.components` | `join`が入れるcert-managerとKnativeと、ワークロード用の`helmfile`の各リリースのDeploymentとDaemonSetが、rolloutを終えてreadyである。`--wait`の間は待つ。テストは、全リリースが一覧にあることと、Namespaceの一致を確かめる。**ワークロードの名前は、テストでは確かめない**（依存chartが手元に無い環境では描画できないため） |

- ワークロードの名前は、一度だけオフラインで突き合わせた（2026-11-29）。`join`が生成する値を層に置いて`workload-cluster.yaml.gotmpl`を`helmfile template`で描画すると、DeploymentとDaemonSetは16件で、一覧のうちリリースから入る16件と名前が一致した。cert-managerとKnativeの7件は、この描画に含まれない（Kindの`default`で確認した）。
- chartがワークロードを追加・改名した場合は、`verify`の一覧も直す。追加を直し忘れると、追加した分は確かめられない。
- StatefulSetは、ワークロード用のリリースには無い。
- 確認（Kind、2026-11-29）: コマンドではなく、一時的なテストから`Run`を実行した。登録情報はテストで作った。ワークロード専用の`wl2`と、ワークロードも動かしている`default`の両方で、4項目が合格した（どちらも2ノード、CRDは24件、コンポーネントは23件）。`default`で登録のissuerを別の値にすると、4項目とも不合格になった。`wl2`は`stack.sh workload`で入れたクラスタで、`join`で入れたクラスタでは確認していない。コンポーネントやCRDが欠けた場合の不合格は、単体テストだけで確認した。

**「身元」の他のクラスタによる拒否（`identity.audience`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkAudience`。Kubernetesのオブジェクトは作らない。

**「身元」のissuerの信頼（`identity.trust`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkTrust`。`--probe-image`は要らず、`composition.cluster`の合格が前提である。

1. 接続先の`default/default`のトークンを、確認専用のaudience（`pkg/clustertrust.Audience`の`minerva-cluster-trust`）で発行する。権限は`default`の`serviceaccounts/token`の作成である。
2. IAMの`CheckClusterTokenTrust`に送る。IAMは、交換とイメージの取得と同じissuerの一覧とJWKSで署名とissuerを検証し、クラスタIDとsubjectを返す。拒否は`FAILED_PRECONDITION`で理由を返す。呼び出し元の資格情報の拒否と区別するため、`UNAUTHENTICATED`にはしない。
3. クラスタIDが対象と一致し、subjectが一致すれば合格にする。iam-adminが登録を読み直すまでの遅れがあるので、`--wait`の間は繰り返す。

- 交換とイメージの取得は、このaudienceのトークンを受け付けないので、送ったトークンは他に使えない。
- 確かめるのは、iam-adminが署名とissuerを受け付けることまでである。Binding、Hydraの信頼、kubeletのcredential providerは確かめない。呼び出しは1つのレプリカに届くので、全レプリカの確認にはならない。
- 確認（Kind、2026-11-29）: `iam-admin`を入れ替え、`default`に一時的なテストから、運用者の実際の資格情報で`Run`を実行して合格した。別のaudienceのトークンは、`FailedPrecondition`（`token has invalid audience`）で拒否された。この時点では、`cluster-automation`の資格情報と、`default`以外のクラスタでは確認していなかった。2026-11-30に、`wl2`への`clusters verify`コマンドで、人のOperatorの資格情報と`cluster-automation`の資格情報のそれぞれで合格した。

1. 値ディレクトリの全クラスタの`connection.yaml`を読む。登録済みのクラスタが1つでも欠けるか、URLが登録と違えば、トークンを発行せずに不合格にする。
2. Platformで、audienceが`<接頭辞>-<クラスタID>`の10分のトークンを発行する。接頭辞は`--audience-prefix`である。
3. 新しいクラスタが、そのトークンを認証することを確かめる（`composition.cluster`が合格したkubeconfigのURLで確かめる）。受け付けないトークンを他が拒否しても、何も分からないためである。受け付けなければ、他には送らない。
4. Platformのapiserverと、`default`と自分以外の全登録クラスタに送る。**401だけを拒否とする。** 認証された場合は不合格で、到達できないなどの他のエラーは「確かめられない」として不合格にする。

- **送るのは、Platformの`default/default`のトークンである。** 選んだ方式（2026-11-29に利用者が選択。`connection.yaml`のURLとCAに、短命のトークンだけを送る）では、新しいクラスタで有効なトークンが他のクラスタに渡る。admin系のSAのトークンを送ると、受け取ったクラスタが侵害されていた場合に、有効な間、新しいクラスタでその権限を使える。`default/default`は、`workload-rbac`が何も権限を与えていない。Kindの`default`（同じchartを入れている）の`kubectl auth can-i --list`では、このユーザー（`system:authenticated`を含む）の権限は、APIの発見と、自分の認証と権限の確認だけだった。`deploy/`に`system:authenticated`へ権限を与える定義は無い（2026-11-29）。`join`と`oidc-trust.sh`が設定する認証は、issuerとaudienceだけを見るので、認証の可否はadmin系のトークンと同じになる。利用者が設定した`existing`のクラスタが、subjectで認証を絞っている場合は、この前提が崩れる。新しいクラスタが絞っていれば3で不合格になるが、他のクラスタが「このaudienceを信頼し、subjectを絞っている」場合は、拒否として扱う。
- 他のクラスタのapiserverに、`verify`を実行する端末から到達できる必要がある。停止中のクラスタが1つでもあると、不合格になる。
- 確認（Kind、2026-11-29）: 一時的なテストから、新しいクラスタを`wl2`として実行した。もう1つのワークロードクラスタは、登録情報をテストで作り、接続先を差し替えた。接続先がPlatformのapiserver（拒否する）なら合格し、`wl2`自身（受け付ける）なら不合格になった。誰も信頼していない接頭辞では、`wl2`が401を返し、不合格になった。実際に2つのワークロードクラスタを使った確認はしていない。

**「隔離」（`isolation`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkIsolation`。`--probe-image`に、接続先のノードが取得できる`cluster-verify-probe`のイメージを指定した場合だけ実行する。指定が無ければ`SKIP`で、接続先に何も作らない。`composition.cluster`が合格していなければ、何も作らずに不合格にする。

1. RuntimeClass `gvisor`のhandlerが`runsc`であることを確かめる。
2. `verify`の実行ごとに実行IDを1つ決め、目印のラベル`paas.dev/verify-run`の値にする。検査を始める前に1回だけ、目印の付いたEnvironmentと、`verify`が直接作ったNamespaceを、実行IDに関係なく削除し、無くなるまで待つ。削除できなければ、リソースを作る検査は何も作らずに不合格にする。目印の無いものには触らない（2026-11-29）。
3. 目印を付けたEnvironmentを2つ作り（IDはどのProjectのものでもないUUID）、`NamespaceReady`を待つ。NamespaceとNetworkPolicyは、そのクラスタのorchestratorが作る。
4. 両方のNamespaceで、gVisorの待ち受けのPodを起動する。禁止される宛先の相手が、実際に待ち受けていることを保証するためである（readinessはkubeletが確かめるので、ポリシーの影響を受けない）。
5. 1つ目のNamespaceの検査のPodから、次の宛先を試す。結果はPodの終了メッセージで受け取るので、ログを読む権限は要らない。結果の無い宛先があれば不合格にする。
6. その実行IDの目印が付いたものを削除し、無くなるまで待つ。失敗や中断の後も行う。残れば不合格にする。

| 宛先 | 期待 |
|---|---|
| 同じEnvironmentの待ち受けのPod | 到達する。通信手段が無いだけのPodが合格しないための対照である |
| クラスタのDNS（`kubernetes.default.svc`の解決） | 解決できる |
| 別のEnvironmentの待ち受けのPod | 拒否される |
| KubernetesのAPI（`default/kubernetes`のClusterIP） | 拒否される |
| ノードのkubelet（内部アドレスの10250。4ノードまで） | 拒否される |
| クラウドのメタデータ（`169.254.169.254:80`） | 拒否される |

- 拒否される宛先は、IPアドレスでだけ指定する。名前だと、解決の失敗が拒否に見える。接続の失敗は、タイムアウトか接続拒否かを区別せず、拒否とする。到達の対象は1回でも通れば不合格で、到達を期待する対象だけを再試行する。
- **クラウドのメタデータの確認は、メタデータのサービスがある環境でだけ意味がある。** Kindでは、全部を許可するポリシーを足しても拒否のままだった（待ち受ける相手がいない）。
- 外向きの通信（インターネット、Storage、レジストリ、Platformの入口）と、Function向けのCiliumのL7の許可は、確かめない。`deploy/helm/tenant-isolation-check`は、そのまま残る。このchartは、Projectのある既存のNamespaceに対して、宛先を値で指定して使う。
- 中断の扱い: CLIはシグナルを処理しないので、Ctrl-Cで止めると、EnvironmentとPodは次の`verify`まで残る。同じクラスタへの同時実行は、互いのリソースを削除するので対応しない。
- 検査用のEnvironmentは、どのProjectのものでもない。実行している間は、そのクラスタの孤立リソースの報告に現れうる。orchestratorは、Namespaceの作成と削除を、そのProject IDで監査に記録する（どちらもコードからの推定で、実機では確かめていない）。
- 実行に要る接続先の権限: Environmentの取得、一覧、作成、削除、Namespaceの取得、一覧、削除、Podの取得と作成、RuntimeClass、Service、Nodeの読み取り。
- 確認（Kind、2026-11-29）: ワークロードも動かしている`default`に、一時的なテストから`Run`を実行した（登録情報はテストで作った）。7件の宛先がすべて期待どおりで合格し、約44秒かかった。検査用のNamespaceに全部を許可するポリシーを足すと、別のEnvironment、KubernetesのAPI、2ノードのkubeletを挙げて不合格になった。目印を付けて先に置いたEnvironmentは、次の実行で削除された。どの実行の後も、検査用のEnvironmentは残らず、テナントのNamespaceの数は変わらなかった。コマンドの通しの実行、ワークロード専用クラスタ、`join`で入れたクラスタ、arm64、非公開のレジストリからのイメージの取得は、確認していない。

**「Platformへの通信」（`to-platform.system`と`to-platform.tenant`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkToPlatform`。`--probe-image`が要る（指定が無ければ2つとも`SKIP`）。`composition.cluster`が合格していなければ、何も作らずに不合格にする。発信元を分けることと、TLSまで確かめることは、利用者が選んだ（ADR-0147の更新）。

宛先は、`join`の工程3の許可の一覧と同じもの（`clustervalues.PlatformEntrances`）で、名前は`platform.domain`から作る。各宛先にはその名前をSNIにしてTLSで接続し、サーバー証明書を名前も含めて検証する。

| 検査 | 発信元 | 宛先 | 検証に使うルート |
|---|---|---|---|
| `to-platform.system` | 目印を付けた専用のNamespace`minerva-verify-<実行IDの先頭>`のPod。テナントの通信制限は無く、RuntimeClassは指定しない（コンポーネントと同じ） | `workload.`、`hydra.`、`iam-authz.`、`otlp.`、`s3.`の8002番 | 接続先の`platform-ca`（ConfigMapの`ca.crt`）だけ |
| `to-platform.tenant` | 検査用のEnvironmentのgVisorのPod（テナントと同じ通信制限） | `api.`、`registry.`、`s3.`の443番と、`nats.`の4222番 | イメージの公的なルート証明書。テナントは設定なしで信頼するためである |

- `platform-ca`は、`paas-system`、`build`、`database`、`function`の4つのNamespaceから読み、全部にあって同じ内容でなければ、何も作らずに`to-platform.system`を不合格にする。コンポーネントは自分のNamespaceのConfigMapを使う。
- **合格で分かるのは、名前が解決でき、接続が通り、証明書が検証できることまでである。** 経路（どのサービスに届くか）、クライアント証明書、トークン、リクエストは確かめない。8002番は、1枚のサーバー証明書がすべての名前を含むので、名前ごとの経路の誤りは分からない。
- `iam-authz.`と`otlp.`は、クライアント証明書を必須にする（TLS 1.3）。TLS 1.3では、クライアントがサーバー証明書を検証した後で、サーバーが拒否を伝える。そのため、証明書を持たないプローブでもハンドシェイクは成功する。検査用のPodに、クライアント証明書の鍵は渡さない。
- 隔離の検査の権限に加えて、Namespaceの作成と、ConfigMapの読み取りが要る。
- Platformのapiserverは試さない。接続するのはPodではなく接続先のapiserverで、Platformのトークンを認証できることは`identity.audience`が確かめる。
- Platformをプライベートなアドレスで公開する構成では、テナントのPodがプライベートの範囲に出られないので、`to-platform.tenant`は不合格になる。テナントも届かないためである。
- 検査のPodは、到達を期待する宛先を先に全部並行に試し、それが終わってから、拒否を期待する宛先を並行に試す（2026-11-29）。順に試すと、全部が不通の場合に`--wait`を超え、理由が分からないまま失敗する。一方、全部を同時に試すと、新しいPodの通信がまだ使えないための接続失敗が、拒否に見える。`isolation`の宛先も同じ。
- 確認（Kind、2026-11-29）: ワークロードも動かしている`default`に、一時的なテストから`Run`を実行した（登録情報はテストで作った）。開発クラスタには`platform.domain`の名前も`platform-ca`も無いので、`*.minerva.example`をTraefikのServiceに解決するCoreDNSのルールと、開発用のサーバーCAを入れた`platform-ca`を一時的に加え、確認の後に戻した。
  - `to-platform.system`: クライアント証明書を必須にする`iam-authz.`と`otlp.`は、実際のTraefikで検証が通った。開発用のサーバー証明書にこの2つしか無いので、残りの3つはx509の名前の不一致で不合格になった。`platform-ca`が空の場合は、4つのConfigMapを挙げて不合格になった。
  - `to-platform.tenant`: TraefikがプライベートなアドレスのClusterIPなので、4つともタイムアウトで拒否された（想定どおり）。
  - どちらの実行の後も、目印の付いたNamespaceとEnvironmentは残らなかった。
  - **未確認:** 全部の宛先が合格する構成（正しい名前の証明書がある、実際のPlatform）、公開の名前の公的な証明書の検証、`join`で入れたワークロード専用クラスタ。Kindの開発スタックの`wl2`はNodePortでPlatformに接続するので、この検査の対象の名前と番号を使わない。

**「通し」（`end-to-end`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkEndToEnd`。`--probe-image`が要る（指定が無ければ`SKIP`）。`composition.cluster`が合格していなければ、何も作らずに不合格にする。

1. 目印を付けたEnvironmentを1つ作り、`NamespaceReady`を待つ。
2. `--probe-image`を「既存のイメージ」にしたBuild（`source.type: image`）を作り、build-controllerが`imageRef`を記録するのを待つ。`Failed`か`Cancelled`になれば、待たずに理由を示して不合格にする。ワークロードクラスタではbuild-controllerが動くので、`verify`が`imageRef`を自分で書くことはしない。
3. そのBuildのRelease（`args: [serve]`、`RollingUpdate`）と、workerのApplicationを作り、`Ready`を待つ。`Degraded`になれば待たない。不合格の詳細には、Namespaceの中のPodの状態（イメージの取得の失敗など）を足す。
4. Applicationだけを削除し、ApplicationとそのDeploymentが無くなることを確かめる。Namespaceの削除でまとめて消すと、Applicationの削除で止まらないことが分からないためである。
5. 目印の付いたものを削除する（隔離の検査と同じ）。

- **`--probe-image`の条件（2026-11-29に利用者が選択、ADR-0147の更新）:** そのクラスタのbuild-controllerが受け付ける参照でなければならない。許可されたレジストリ（`PLATFORM_ALLOWED_IMAGE_REGISTRIES`。設定が無ければ制限しない）にあり、digestで固定するか、認証なしでタグを解決できること。Platformのレジストリのイメージは、Project IDが一致しないので使えない。条件に合わなければ、`end-to-end`はBuildの理由を示して不合格になる。隔離と「Platformへの通信」は、Podがイメージを直接取得するので、この条件を持たない。digestで固定した参照は、build-controllerがレジストリに問い合わせずに記録するので、ノードが取得できるかはPodで分かる。
- workerにするのは、ホスト名、経路、認証が要らないためである。`apps`の入口は`storage-ingress`で確かめる。Function、Job、Database、Flaggerのcanary、Git のソースからのBuild（Build Pod、レジストリへのpush）は、確かめない。公開APIからの経路も通らない。
- 検査用のProject IDは、どのProjectのものでもない。build-controllerの`build.succeeded`と、orchestratorの`release.rollout_succeeded`が、Platformの通知に届く。この2件は宛先を解決できない（`PermissionDenied`）。notification-workerは、保存から24時間を過ぎても拒否されるイベントを打ち切るので、再試行はそこで終わる（2026-11-29に利用者が選択。[通知の設計書](./notification-service-design.md)の「fan-outの失敗の扱い」。Kindで、保存の時刻を25時間前にした2件が打ち切られ、新しいイベントの再試行が続くことを確認した）。打ち切るまでの24時間は、2分ごとの警告のログが出る。監査のイベントも、そのIDで記録されると考えられる（コードからの推定）。
- 隔離の検査の権限に加えて、Build、Release、Applicationの作成と取得、Applicationの削除、Deploymentの取得、Podの一覧が要る。
- 確認（Kind、2026-11-29）: ワークロードも動かしている`default`に、一時的なテストから`Run`を実行した（登録情報はテストで作った）。Kindに読み込んだタグだけのイメージは認証なしで解決できないので、ノードのcontainerdで`docker.io/library/cluster-verify-probe@sha256:…`の参照を付けた。この参照で合格し、検査用のEnvironmentは残らなかった。存在しないdigestでは、`ImagePullFailed`とPodの`ErrImagePull`を示して不合格になり、後片付けもされた。この時点では、タグ指定の参照の解決、公開レジストリからの取得、ワークロード専用クラスタ、`join`で入れたクラスタ、コマンドの通しの実行は、確認していなかった。
- 確認（Kind、2026-12-01）: `wl2`（`stack.sh workload`で入れた状態）に、一時的なテストから通しの検査と後片付けだけを実行した（コマンドではない）。`--probe-image`は`docker.io/rancher/mirrored-pause:3.6`（引数を無視して動き続ける公開イメージ）である。build-controllerがタグをdigestに解決し、workerのApplicationが`Ready`になり、削除できた。目印の付いたEnvironmentとNamespaceは残らなかった。このイメージには探査の機能が無いので、隔離などの他の検査には使えない。非公開のレジストリは、確認していない。

**「ストレージと公開」（`storage-ingress.volume`と`storage-ingress.entrance`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkVolume`と`checkEntrance`。

- **`volume`:** `--probe-image`が要り、`composition.cluster`の合格が前提である。目印を付けた専用のNamespace`minerva-verify-volume-<実行IDの先頭>`に、StorageClassを指定しない1GiのPVCを作る。それをマウントしたプローブのPod（`write`の検査。RuntimeClassは指定せず、`fsGroup`を付ける）が、ファイルを書いて読み戻し、削除する。検査用のEnvironmentのNamespaceは、ResourceQuotaがPVCを許さないので使わない。Namespaceごと削除する。
  - 確かめるのは、コンポーネントがデータを置く既定のStorageClassである。テナントのDatabaseが使うクラスは確かめない。StorageClassの`reclaimPolicy`が`Retain`なら、ボリュームは残る。
  - 権限は、`to-platform.system`の分に加えて、PersistentVolumeClaimの作成が要る。
- **`entrance`:** 接続先に何も作らないので、`--probe-image`が無くても実行する。`verify`を実行する端末から、`https://verify-<実行IDの先頭>.<id>.apps.<domain>/`にプロキシを使わずに接続する。公的なルート証明書で名前を検証し、HTTPの応答があれば合格にする（その名前のApplicationは無いので、状態コードは問わない。リダイレクトは追わない）。`--wait`の間は繰り返す。
  - 合格で分かるのは、そのクラスタ用の2段の名前が解決でき、その名前の公的な証明書を持つ入口が443で応答することである。**解決先がこのクラスタであることは確かめない。** 80番、Applicationへの経路、独自ドメインも確かめない。ステージングのACMEサーバーの証明書は、不合格になる。
- 確認（Kind、2026-11-29）: `default`に一時的なテストから`Run`を実行した。`volume`は実際のPVC（`standard`、`WaitForFirstConsumer`）で合格し、検査用のNamespaceとPVは残らなかった。`entrance`は、Traefikの`apps`の入口（9443）にport-forwardでつないだ。開発用の証明書は`*.apps.localtest.me`だけを持つので、2段の名前の不一致で不合格になった。**公的な証明書を持つ実際の入口での合格は、確認していない**（合格の判定は、`httptest`のTLSサーバーの単体テストだけ）。

**「監視」（`monitoring`、2026-11-29）:** `cli-operator/internal/clusters/verify`の`checkMonitoring`。`--probe-image`は要らず、`composition.cluster`の合格が前提である。そのクラスタのAlertmanager（`monitoring/alertmanager:9093`）には、apiserverのServiceプロキシで接続する（`monitoring`の`services/proxy`の取得と作成の権限が要る）。

1. 常に発火している`Watchdog`が、Alertmanagerにあることを確かめる。Prometheusからの経路の確認である。
2. 検査用のアラート`MinervaClusterVerify`（`severity: info`、`cluster: <id>`）を1件送る。`job`は実行ごとに変える。前の実行と同じグループに入ると、`group_interval`（5分）まで送られないためである。
3. Discordかslackのintegrationで、送信の成功の数が増えることを`--wait`の間確かめる。成功の数は、`alertmanager_notification_requests_total`から`..._requests_failed_total`を引いた差である。失敗のリクエストか、打ち切った通知（`alertmanager_notifications_failed_total`）が増えたら不合格にする。`alertmanager_notifications_total`は**送信の前に**増えるので、使わない（v0.28.1の`notify/notify.go`で確認した）。
4. 結果にかかわらず、そのアラートを無効化（silence）する。解消の通知が2通目にならないようにするためである。無効化した警告は、解消も送られない。無効化できなければ不合格にする。

- 合格で分かるのは、通知先が通知を受け付けたことまでである。**チャンネルに表示されたかは、人が見る。** 指標はintegrationごとなので、どのアラートの通知かは分からない。ハートビートも同じ通知先に送るので、その送信でも合格しうる。実際のアラートのルール（発火の条件）は確かめない。
- ブリッジ（`webhook`のintegration）は数えない。
- `verify`を実行するたびに、通知先に1通届く（2026-11-29に利用者が選択、ADR-0147の更新）。
- 確認（Kind、2026-11-29）: `default`に一時的なテストから`Run`を実行した。送信先は実際のDiscordで、約40秒で合格した。`integration="discord"`のリクエストは1件だけ増え、失敗は増えなかった。検査用のアラートは`direct`に振り分けられ、無効化されて`suppressed`になった。アラートの期限の約3分後に確かめると、アラートは消えていて、リクエストの数は増えていなかった（解消の通知は送られなかった）。失敗する通知先と、`Watchdog`が無い場合は、単体テストだけで確認した。ワークロード専用クラスタでは確認していない。

| 分類 | 確認すること |
|---|---|
| 隔離 | RuntimeClass `gvisor`のPodが起動する。テナントの別のEnvironmentへの通信と、禁止した宛先への通信がNetworkPolicyで拒否される（既存の`deploy/helm/tenant-isolation-check`を使えるか確認する） |
| 構成 | ノードのアーキテクチャが登録の`arch`と一致する。必要なCRDがあり、コンポーネントがReadyである |
| イメージの取得 | コンポーネントのイメージを取得できる（「構成」に含まれる）。テナントのイメージをPod自身のトークンで取得できること（kubeletのcredential provider）は、受け入れ検査に含めず、`activate`の後に確かめる |
| ストレージと公開 | PVCが作れる。`apps`の入口に到達でき、DNSと証明書が正しい（実装した内容は、上の「ストレージと公開」） |
| 監視 | そのクラスタのアラートが通知先に届く（実装した内容は、上の「監視」） |
| Platformへの通信 | ワークロードからPlatformの入口（RPC、トークン、S3、テレメトリ）に到達できる |
| Platformからの通信 | **Platformの全対象サービスが、このクラスタを認識していて到達できる** |
| 身元 | このクラスタが発行したトークンをIAMが受け付ける。このクラスタ向けのadmin系のトークンが、他のクラスタで拒否される。Bindingを使うWorkload Identityの交換は、`activate`の後に確かめる |
| 通し | 検査用のリソースを作成して削除できる |

「Platformからの通信」の対象は、`deploy/dev/cluster/stack-values/kube-clusters.tsv`の9リリースと、project-admin、iam-adminである。rolloutの完了も確認する（古いPodは新しいクラスタを知らない）。確認の方法は、指標である（6.5、ADR-0147の更新）。

`STANDBY`のクラスタにはProjectが無いので、「通し」は、`verify`が検査用のEnvironmentとApplicationのCRDを新しいクラスタに直接作り、Readyになることを確かめて削除する（2026-11-29に決定、ADR-0147の更新）。公開APIからの作成の経路は通らない。実装した内容は、上の「通し」にある。

### 6.5 今の手順の調査（Phase 5、2026-11-29）

コードとスクリプトを読んで確認した。クラスタを実際に追加して確かめてはいない。対象は`deploy/infra/vultr/wire/`の`wire.sh`、`prereqs.sh`、`lib.sh`と、`deploy/dev/cluster/`の`bootstrap.sh`、`oidc-trust.sh`、`kube-clusters.sh`、`stack.sh`である。

#### 今の手順の分類

順序はOCIの初回構築のもの。「ノード」は、SSHかノードのファイルの変更が要る工程を表す。

| 工程 | 対象 | ノード | 共通にできる処理 | 環境に依存する部分 |
|---|---|---|---|---|
| `kubeconfigs` | 全 | 要 | ノードがReadyになるのを待つ | k3sのkubeconfigのパス、`ubuntu`ユーザー、`api-<id>.<domain>`、cloud-init |
| `trust` | ワークロード | 要 | AuthenticationConfigurationの生成（`mc_auth_config`） | k3sの`config.yaml`への追記と再起動 |
| `registry-auth` | 全 | 要 | なし | k3sの`registries.yaml`。非公開イメージの場合だけ要る |
| `values` | 全 | 不要 | クラスタ別の値の生成（`mc_workload_values`） | 一覧と公開アドレスをtofuの出力から取る。Hydraと証明書の名前の付け方 |
| `secrets` | Platform | 不要 | `kube-clusters` Secret（9リリース）、`cluster-ca` | **登録する全クラスタの分を毎回作り直す** |
| `prereqs` | ワークロード | 不要 | Namespace、cert-manager、ワイルドカード証明書、独自ドメインのIssuer、仮のSecret、Knative | DNS-01はCloudflare固定。仮のSecretとwebhookは開発用の`stack.sh`の関数を読み込んで作る |
| `mtls` | Platform、ワークロード | 不要 | クライアント証明書の発行と配布、`platform-ca` | なし |
| helmfile | ワークロード | 不要 | `workload-cluster.yaml.gotmpl` | 値は実行者の手元のファイル（4層のディレクトリ） |
| `pull-credentials` | ワークロード | 要 | RBAC | kubeletのcredential providerのバイナリと設定をノードに置き、k3sを再起動する |
| `bootstrap` | Platform、ワークロード | 不要 | クラスタ別の信頼済みSAとHydra client | 下記 |
| helmfile（2回目） | ワークロード | 不要 | 同上 | 同上 |

`oidc-trust.sh`と`kube-clusters.sh`は、同じ処理のKind版である。`kube-clusters.sh`は、Kindだけの仕組み（`k8s-oidc-proxy`と、そのための長期トークン）も持つ。

**既存のクラスタ（`distribution: existing`）:** `trust`、`registry-auth`、`pull-credentials`は、ノードとapiserverの設定を変える。SSHやapiserverの起動引数に触れない環境（管理型のKubernetesなど）では、`join`は実行できない。この3つは利用者の作業とし、`preflight`と`verify`で結果を確認する形になる。apiserverが外部のissuerを信頼する設定ができない環境は接続できない。

#### `bootstrap.sh`の1クラスタ分の実行

そのままでは実行できない。

- **分けられる部分:** ワークロードクラスタごとの処理は、4つの信頼済みSAの作成と登録で閉じている（`database-backup-credentials-<id>`、`build-controller-<id>`、`orchestrator-<id>`、`function-trigger-dispatcher-<id>`。関数は`bootstrap_workload_sa`）。
- **混ざっている処理:** スクリプト全体は、Platformの全サービスのSAの作成、Platformのhelmfileの再適用、Deploymentの再起動、全カタログの取り込み、`DEV_WORKLOAD_CLUSTERS`のクラスタの有効化（開発用）も行う。`join`は有効化をしてはならない。
- **別の端末から再実行すると、secretが作り直されていた（2026-11-29に直した）。** `bootstrap_sa`は、「設定済み」かどうかを、クラスタのSecretと、実行者の手元のoverlayファイルにあるclient IDの両方で判断していた。手元にファイルが無いと未設定とみなし、既存のSAのsecretをローテーションした。今は、手元のoverlayに無ければ、対象のクラスタのHelmリリースの値にあるclient IDで判断し、一致すればoverlayを書き直す（書き直さないと、直後の`stack.sh up`がclient IDを値から落とす）。リリースを読めない場合は、「無い」と扱わずに止まる。overlayにもリリースにもclient IDが無い場合は、これまでどおりローテーションする。リリースを、client IDの無い値で適用し直した場合がこれに当たる。`join`でも同じ判断にする。

#### クラスタの追加で変わるもの（ADR-0147のContextの表に足すもの）

ADR-0147の表の5項目はコードで確認できた。表に無いものは次のとおり。

| 対象 | 内容 |
|---|---|
| DNS | `api-<id>.<domain>`、`*.<id>.apps.<domain>`のレコード |
| DNS（独自ドメインの検証） | `routing-probe.apps.<domain>`に、新しいクラスタの入口のアドレスを足す。routing-adminはアプリ用ドメインをインストール全体で1つだけ持つ（`deploy/infra/vultr/main.tf`のコメント）。**apexの独自ドメインは、クラスタが複数あると使えない**（既存の制限） |
| ネットワークの許可 | ワークロード→Platformの6443、8002、4222と、Platform→ワークロードの6443。admin系のchartのNetworkPolicyは受信だけを制限するので、変更は要らない |
| 監視 | ワークロードのPrometheusの`clusterID`と、Secret `monitoring/alertmanager-webhook`（Phase 4） |
| ノードの設定 | `trust`、`registry-auth`、`pull-credentials` |
| 既存のクラスタ | 各orchestratorの`config.egressPortLimits`（全ノードの公開アドレス） |

#### Platformの値の持ち方（問題）

今の手順では、Platformと各クラスタのHelmの値は、実行者の手元のファイルにある（helmfileの4層の値ディレクトリ。gitの管理外）。`values`と`secrets`は、全クラスタの一覧から毎回作り直す。登録情報（`ListClusters`）から分かるのは、ID、アーキテクチャ、API server、issuer、JWKSのURLだけで、各クラスタのCAやノードの公開アドレスは分からない。

そのため、`join`を別の端末やCIから実行すると、次のどちらかが起きる。

- 手元の値だけでPlatformに適用すると、**手元に無い既存のクラスタが接続情報から消える。** `ACTIVE`のクラスタで起きると、4.1の不変条件が破れる。
- 稼働中のリリースの値に足す形（`helm upgrade --reset-then-reuse-values`）で適用すると、利用者の値ファイルと食い違う。次の`helmfile sync`で、追加したクラスタが消える。

**決定（2026-11-29、ADR-0147の更新）:** 運用者が共有するhelmfileの値ディレクトリ（全クラスタ分）を正とする。`join`はそこに値を書いてから適用し、適用の前に、登録されている全クラスタが値と接続情報に含まれることを確かめる。欠けていれば、何も変更せずに失敗する。

#### 前提条件（`create`と`join`の前に利用者が用意するもの）

| 分類 | 必要なもの |
|---|---|
| マシン | amd64かarm64のLinux。1クラスタは1アーキテクチャ（ADR-0144）。SSHとsudo。`create`の対象のOSとバージョンはPhase 8で固定する。OSのufwは無効にする（有効だとPodの通信が落ちるため、`create`は`machine`の検査で止める。ufwの設定は変えない。通信の制限はマシンの外で行う） |
| 外向きの接続 | イメージとchartの取得、ACME。外部接続の無い環境は対象外 |
| ネットワーク | 上の表の許可。テナントに公開する80と443 |
| LB | 今の構成はノードの80と443を直接使う（k3sのservicelbは無効）。外部のLBを置く場合は、利用者が用意する |
| DNS | 上の表のレコード。DNS-01で証明書を発行できるゾーン（今の手順はCloudflareだけ） |
| ストレージ | PVCを作れるStorageClass |
| レジストリ | 非公開のイメージを使う場合は、読み取り専用のトークン |
| 通知先 | DiscordかSlackのwebhook |

#### 各サービスがクラスタを認識したことの確認方法

admin系の9リリースは、どれも`pkg/kubeclient.Registry`でクラスタの一覧と接続を持つ。ここに共通の確認を足せる。一覧は起動時に固定されるので、**全レプリカ**を確認する（古いPodは新しいクラスタを知らない）。

**決定（2026-11-29、ADR-0147の更新）はA。** 対象はadmin系の9リリースの全レプリカである。

**実装（2026-11-29）:** `pkg/kubeclient`の`Registry.StartReachabilityProbe`を、9リリースの各`main.go`が起動する。指標は`minerva.kube.cluster.reachable`（Prometheusでは`minerva_kube_cluster_reachable{cluster}`）で、`1`が到達できる、`0`が使えないことを表す。

- 起動の直後と、その後30秒ごとに、全クラスタを並行して確認する（1回の確認は最長10秒）。指標の収集は、最後の結果を返すだけで、apiserverを呼ばない。
- 確認は、サービス自身の接続設定（projected token）でのAPIのdiscovery（`GET /api`）である。`/version`やヘルスチェックは匿名でも読めるので、トークンが無くても成功してしまう。RBACの権限とCRDの有無は確認しない。CRDは6.4の「構成」で確認する。RBACの権限は、どの検査も確認していない。
- 最初の結果が出るまで、系列は出さない。そのサービスが知らないクラスタの系列も出ない。このため`verify`は、「`0`が無い」ではなく、**対象の全Podが`1`を出している**ことを確かめる。Podの一覧はPrometheusからは分からないので、レプリカ数との突き合わせが必要である。
- `paas.dev/scrape`の付いたPodは`annotated-pods`ジョブがPodごとに収集し、`job`（アプリ名）と`pod`のラベルが付く。
- `kube-clusters.tsv`の全リリースが起動していることは、`pkg/kubeclient`のテストで確かめる。
- Kind（`default`と`wl2`）で確認した。`wl2`の停止中は、9リリースの全Podが`default=1`、`wl2=0`を出し、起動すると再起動なしで`wl2=1`になった。

| 案 | 内容 | 評価 |
|---|---|---|
| A（採用） | `Registry`が、クラスタごとの到達の可否を指標にする（例: `minerva_kube_cluster_reachable{cluster}`）。`verify`はPlatformのPrometheusに問い合わせ、対象の全Podが`1`を出していることを確認する | 実装が1か所。レプリカを漏らさず、接続が切れたときのアラートにも使える。`verify`にPlatformのPrometheusへの経路が要る。反映は収集の間隔だけ遅れる |
| B | 各サービスの内部RPC（`ServiceOperatorService`）に、認識と到達を返すRPCを足す | すぐに結果が返る。RPCはService経由で1つのレプリカにしか届かないので、全レプリカの確認が別に要る。`application-webhook`にはこのRPCが無い |
| C | `verify`が各Podのメトリクスのポートに直接つなぐ | Prometheusが要らない。Podを列挙して接続する権限と経路が要る |

どの案でも、project-adminは`ListClusters`で、iam-adminはWorkload Identityの交換（6.4の「身元」）で確認する。

**`verify`の側の判定（2026-11-29、実装済み）:** `cli-operator/internal/clusters/verify`の`CheckRecognition`。対象は`kube-clusters.tsv`の9サービスで、一覧の一致はテストで確かめる。

- Deploymentは、Namespaceと、PodのServiceAccountで特定する。リリース名とは一致しない（`function`リリースは`function-admin`）。
- 各Deploymentで、rolloutが完了している（古いPodが無く、すべて更新済みでready）ことと、**readyなPodの1つ1つが、名前で**`1`を出していることを求める。件数の比較では、何も出していないPodを見落としうる。レプリカが`0`の場合と、Deploymentが無い場合も不合格にする。
- PlatformのPrometheusには、Platformのkubeconfigで、apiserverのServiceプロキシを通して問い合わせる（`monitoring/prometheus:9090`）。`monitoring`の`services/proxy`の権限が要る。ADR-0147の「`verify`を実行する側にPrometheusへの経路が要る」は、これで満たす。
- 指標は確認と収集の間隔だけ遅れるので、`WaitFor`で、期限まで繰り返す。期限切れで打ち切られた回の結果は捨て、その前の失敗を報告する（Kindで、最後の回が本当の理由を上書きするのを確認して直した）。
- 確認（Kind、2026-11-29）: `default`は合格した。`wl2`の停止中は、9サービスのPodがすべて到達できないとして不合格になり、知らないクラスタIDは、すべて指標が無いとして不合格になった。

### 6.6 admin系のトークン（Phase 0、2026-11-29）

- admin系の9リリースのchartは、`kubeClusters.tokenAudiencePrefix`を指定すると、`kubeClusters.files`の`default`以外のクラスタごとに、projected tokenを1つ作る。audienceは`<接頭辞>-<クラスタID>`、パスは`/var/run/secrets/minerva-workload/<クラスタID>/token`である。audienceはchartが組み立てるので、2つのクラスタに同じ値を指定することはできない。
- クラスタのkubeconfigの`tokenFile`は、自分のクラスタのパスを指す。
- ワークロードのapiserverは、自分のaudienceだけを信頼する（OCIは`wire.sh`の`trust`、Kindは`oidc-trust.sh`）。接頭辞の既定値は`minerva-workload-api`である。
- クラスタを追加すると、トークンが増えるのでrolloutが要る（接続情報の追加で元々必要である。ADR-0147の4）。
- `join`は、apiserverに信頼させるaudienceと、chartに指定する接頭辞を一致させる。
- apiserverの認証設定を変えられない環境向けの`kube-cluster-token-renewer`は、各ワークロードクラスタ自身が発行したトークンを使うので、この分離の対象外である。

### 6.7 `preflight`（2026-11-29、実装済み）

`minerva-operator clusters preflight -f <設定ファイル>`。何も変更しない。全項目を実行して一覧にし、1つでも`FAIL`があれば失敗で終わる。接続できないために確かめられない項目は、`FAIL`にする。1項目の上限は20秒である。実装は`cli-operator/internal/clusters/preflight`。

| 項目 | 対象 | 確認すること |
|---|---|---|
| `tools` | 実行する端末 | `helm`と`helmfile`がある。`k3s`は`ssh`も |
| `platform.registry` | Platform | 実行者の資格情報で`ListClusters`を呼べる（人のOperatorか`cluster-automation`） |
| `platform.kubernetes` | Platform | Platformのkubeconfigで、issuerを読める |
| `registration` | Platform | IDが未登録か、同じアーキテクチャで登録済み（再実行できる）。別のアーキテクチャで登録されたIDは不合格 |
| `dns` | DNS | `<id>.apps.<domain>`の下の名前が解決できる（ワイルドカード）。実行する端末の名前解決で確かめ、アドレスが入口のものかは確かめない |
| `cluster.nodes` | 全 | ノードが1つ以上あり、すべてReadyで、アーキテクチャが`arch`と一致する |
| `cluster.gvisor` | 全 | RuntimeClass `gvisor`があり、handlerが`runsc`である。Podは起動しない |
| `cluster.cilium` | 全 | `cilium.io/v2`の`ciliumnetworkpolicies`が提供されている。ポリシーが効くかは確かめない |
| `cluster.storage` | 全 | 既定のStorageClassがある |
| `cluster.issuer` | 全 | issuerが、Platformと登録済みの他のクラスタのどれとも違う。接続中のクラスタが登録済みなら、登録のissuerと同じ。DBに一意の制約は無く、k3sやKindは既定値のままだと重なる |
| `cluster.jwks` | 全 | `/openid/v1/jwks`が、資格情報なしで読める（iam-adminはCAだけで取得する）。実行する端末のkubeconfigのURLで確かめる |
| `cluster.trust` | `existing` | Platformの`application/application-admin`の短命トークン（audienceは`<接頭辞>-<ID>`、10分）で、`platform:system:serviceaccount:application:application-admin`として認証される。送る資格情報はこのトークンだけである。接頭辞は`--audience-prefix`（既定`minerva-workload-api`） |
| `node <host>` | `k3s` | SSHと、パスワードなしのsudoが使え、`uname -m`が`arch`と一致する。OSは表示するだけで、対象のOSはPhase 8で固定する |
| `later` | — | `SKIP`。Platformとの間の通信、イメージの取得、公開の入口、証明書、アラートの到達は、変更しないと確かめられないので、`join`と`verify`で確かめる |

- `existing`では、apiserverの信頼の設定は利用者の作業なので（6.5）、`preflight`の時点で合格する必要がある。`k3s`では`join`が設定するので、`cluster.trust`は`SKIP`にする。
- `k3s`は、`kubeconfigFile`が必須なので、クラスタがある前提で、クラスタの検査も行う（2026-11-30に変更。それまではノードの検査だけだった）。`create`の前の検査は、Phase 8で扱う。
- SSHはホスト鍵の確認を求めないので（`BatchMode`）、ホスト鍵は`ssh`に登録済みである必要がある。
- `cluster.trust`はトークンの発行を要するので、Platformのkubeconfigに`serviceaccounts/token`を作る権限が要る。トークンは出力しない。オブジェクトは作らない。
- 確認（Kind、2026-11-29。`cluster.jwks`を足す前）: `wl2`を`existing`として全項目に合格した。違う接頭辞では`cluster.trust`だけが不合格になり、未登録のID `wl9`では`cluster.issuer`（`wl2`と重複）と`cluster.trust`が不合格になった。ドメインは`localtest.me`を使った。`k3s`のSSHの検査は、この時点では偽の`ssh`コマンドを使うテストだけだった（2026-12-02にコンテナの実際のk3sで確認した。実機は未確認）。

### 6.8 `remove`（2026-11-30、実装済み）

一度もProjectを持っていないクラスタを、インストールから取り除く（ADR-0147の更新）。接続先には接続しない。

```
minerva-operator clusters remove <ID> --values-dir <ディレクトリ> --platform-kubeconfig <ファイル> [--repo <チェックアウト>] \
  [--connected-config <残るクラスタの設定ファイル>]...
```

確認を求める（端末でなければ`--yes`が要る）。人のOperatorが実行する。事前の確認は何も変更せず、1つでも失敗すれば、どの工程も実行しない。

| 確認 | 内容 |
|---|---|
| `guard.repository` | `--repo`が、このリポジトリのチェックアウトである |
| `guard.operator` | 実行者が人のOperatorである |
| `guard.registration` | `default`でない。登録の行があれば`STANDBY`で、予約が0であり、値ディレクトリに接続情報がある（`join`は登録の前に書くので、無ければ値ディレクトリの指定違いと扱う）。行が無ければ、接続情報がある |
| `guard.values` | 他の登録済みの全クラスタの接続情報がある |
| `guard.endpoints` | Platformのkubeconfigを読める |
| `guard.platform-layers`、`guard.platform-connections` | `join`と同じ。稼働中の接続のうち、外れてよいのは対象のクラスタの分だけである |
| `guard.connected-clusters` | 対象に公開アドレスがあれば、`join`と同じく、残る接続済みの全クラスタの設定ファイルがある。公開アドレスが無ければ、`--connected-config`を指定しない |
| `guard.orchestrators` | 対象に公開アドレスがある場合だけ。残る各orchestrator（兼任の`default`を含む）で、変わるのが通信制限だけである。稼働中の制限が外れてよいのは、対象のアドレスと**範囲が完全に一致する**ものだけである（`/32`か`/128`） |

| 工程 | 内容 |
|---|---|
| `project-admin` | 対象を除いた生成の層を書き、project-adminだけを適用する。以後、対象は`ACTIVE`にできない（4.1） |
| `connections` | `kube-clusters`と`cluster-ca`を適用し、対象のキーがSecretに残っていないことを確かめて、残りの10リリースを適用して入れ替える。別の管理者も持つキーは、server-side applyで消えないので、失敗にする |
| `unregister` | 登録の行があれば`RemoveCluster`を呼び、一覧から消えて、他の登録が変わっていないことを確かめる |
| `trusted-services` | 工程7が作る4つの名前のServiceAccountの、信頼済みの登録を取り消す。`registry-cache-sync-<id>`は`registry`グループから外す（`LeaveServiceGroup`）。ServiceAccountとHydra clientは残る |
| `mtls` | Platformの、対象のクライアント証明書の`Certificate`とSecretを削除する。発行済みの証明書は期限まで有効である |
| `existing-clusters` | 対象に公開アドレスがあれば、残るorchestratorに、**残るクラスタの接続情報から作り直した**制限を適用する（`join`の工程9と同じ処理）。対象のアドレスを引き算しないので、別のクラスタやPlatformと共有するアドレス（NATなど）の制限は残る |
| `values` | `<ID>/connection.yaml`と`<ID>/generated/`を削除する。`<ID>/values`と`<ID>/bootstrap`は残る |

途中で失敗した場合は、同じコマンドを再実行する。行を消した後の再実行は、接続情報のファイルで対象とそのアドレスを判断するので、このファイルは最後に消す。

制限を外した後は、残るクラスタのテナントが、対象だけが持っていたアドレスの全ポートに届く。対象のマシンが動き続けると、apiserverやkubeletのポートも届くようになる。マシンを撤去するか、他のクラスタからの通信を閉じる（コマンドは確かめない）。

**確認（Kind、2026-11-30）:** `project-admin`をこのコードのイメージに入れ替えた。上の2回目と同じ方法で、架空の`wlx`の追加を工程6の途中で失敗させ（`application-admin`は`failed`）、不正な値だけを直して、戻さずに`clusters remove wlx`コマンドを実行した。確認と工程の全部が合格した。

- `clusters`テーブルは、失敗させる前の控えと全列が一致した。`wlx`は、11リリースの値とマニフェスト、`kube-clusters`、`cluster-ca`、値ディレクトリのどれにも残らなかった。`default`と`wl2`の接続先とトークンのファイルは、控えと同じだった。
- IAMの信頼の同期のエラーは、削除の前の回（14:19:42 UTC）には`wlx`を含み、次の回（14:24:42 UTC）には含まなかった。
- `join`が生成する内容と開発スタックの設定は形が違うので、`cluster-ca`が残るなどの差は出る。確認の後、`join`の確認と同じ方法で控えの状態に戻した。`project-admin`のイメージは、このコードのままである。
- **確かめていないもの:** `wlx`は工程7に進んでいないので、信頼済みSAの取り消しと、クライアント証明書の削除（どちらも対象が無かった）は、単体テストだけである。実行中の`activate`や自動の切り替えを拒否することも、単体テストだけである。

**公開アドレスがあるクラスタの削除の確認（Kind、2026-12-01）:** 架空の`wlx`（公開アドレスは文書用の`203.0.113.10`）を、一時的なテストで工程6、7、9まで進めてから、`clusters remove wlx --connected-config wl2.yaml`コマンドを実行した。クライアント証明書は、開発スタックのmTLSがopensslのCAを使うので、工程4を実行せず、使い捨ての自己署名の`Issuer`で同じ名前の`Certificate`を作った。`wlx`の接続先は、メモリ上の偽のクラスタである（削除は接続先に接続しない）。

- `--connected-config`を指定しないと、`guard.connected-clusters`で拒否し、何も変更しなかった。
- 指定すると、確認と工程の全部が合格した。`default`と`wl2`のorchestratorの`PLATFORM_EGRESS_PORT_LIMITS`が無くなった。`default`では、環境Namespaceの`allow-egress-port-limited`が空になり、`allow-egress-internet`の`except`からアドレスが消えた。`wl2`のNetworkPolicyは確かめていない（`wl2`のorchestratorのイメージが古く、`allow-egress-port-limited`を作らない）。
- 取り消し済みのSAをもう一度取り消しても、実際のIAMは成功した（2つで確認）。`existing-clusters`で止まった後の再実行は、`trusted-services`を通過できる。
- 工程7で作った4つのSAの信頼が取り消され、クライアント証明書の`Certificate`とSecretが消えた。行と、9つの`kube-clusters`のキーも消えた。値ディレクトリには、`wlx/bootstrap`だけが残った。
- 準備の工程9で、接続済みの`wl2`のorchestratorに新しい制限が適用できた（`join`の工程9を、接続済みのワークロードクラスタに実行した初めての確認。コマンドではない）。
- 準備の工程6は、`wl2`を起動したまま実行すると、ホストの高負荷の中で、テストに付けた外側の時間制限が打ち切り、`application-admin`が`failed`になった。`wl2`を停止して再実行すると、完了した。
- 確認の後、`helm rollback`などで戻し、Platformの12リリースの値とマニフェスト、`kube-clusters`、`cluster-ca`が無いこと、Podの定義の注釈、`clusters`テーブルの全列が、控えと一致した。`wl2`のorchestratorの値も戻した。4つのSAとHydra clientは、削除の手段が無いので、開発クラスタに残る。

できないこと: `ACTIVE`と`DRAINING`のクラスタの撤去（ADR-0146の6）。

### 6.9 再起動なしの追加（Phase 10、設計の案。2026-12-01）

**状態: 一部実装（2026-12-04）。** 2026-12-01は後回しと決めたが、2026-12-04に利用者が実装を指示し、接続はA、トークンは2、project-adminはアを選んだ。Goの読み直し、chart、CLIの値の生成、開発用スクリプトは実装し単体テストを通した。**実機（Kind、OCI）では未確認**。残りは本節末の「実装した範囲と残り」。以下は、決める前の案の記述である。 コードとchartを読んで書いた。クラスタは起動しておらず、攻撃の経路も再現していない。

目的は、`join`がPlatformのrolloutを伴わないようにすることである。有効化は、今も再起動が要らない（ADR-0147の4）。このため、得られるのは、接続の段階の失敗の影響が小さくなることと、時間が短くなることだけである。

#### 今、Platformの再起動が要る理由

| 対象 | 固定されるもの | 再起動なしにするのに要る変更 |
|---|---|---|
| admin系の9リリース: projected token | audienceがPodの定義にある（6.6）。クラスタを足すと定義が変わる | 下の「トークン」。**接続の読み直しだけでは無くならない** |
| admin系の9リリース: 接続 | `PLATFORM_KUBE_CLUSTERS`（IDとパスの表。環境変数）。`Registry`が作ったclientとREST設定を持ち続ける。`workloadobs-admin`の`RegistryTransport`は、HTTP clientを別に持ち続ける | 下の「接続情報の渡し方」。変わったclientを捨てる |
| 起動時の`ClusterIDs()`を受け取る処理 | `application-admin`（クォータの報告、孤児の報告、イメージの利用、EnvironmentとProjectの削除）、`function-admin`（クォータの報告、横断の一覧）、`database-admin`（クォータの報告、Projectの削除、横断の一覧）、`config-admin`（GC） | 一覧を値でなく、呼ぶたびに読む関数で受け取る。使用量の収集、GitHubの資格情報の検索、Webhook、`Routed`、到達の確認は、今も呼ぶたびに読む |
| 到達の指標 | 結果の表から項目を消さない | 外れたクラスタの結果を消す |
| project-admin | `PROJECT_ADMIN_CLUSTERS`（環境変数）を起動時にDBへ同期する。`WithConfiguredClusters`も起動時の一覧 | 下の「project-admin」 |
| iam-admin | CAの束を起動時に1回読む（`IAM_ADMIN_CLUSTER_CA_FILE`）。ConfigMapはディレクトリでマウントしている | ファイルの変化で、JWKSを取るHTTP clientを作り直す |
| `join`と`clusters remove` | 接続の要約値を注釈に付けて、rolloutを起こす | 注釈をやめ、読み込みの完了を指標で待つ |
| orchestrator | `egressPortLimits`は、全クラスタのノードの公開アドレスに依存する | **本設計では扱わない。** 公開アドレスがある構成では、接続済みのクラスタと兼任の`default`のorchestratorは、再起動が残る |

IAMのissuerの一覧とHydraのtrust grantは、今も実行中に読み直す。工程7と8の値は、ワークロードクラスタのリリースだけが使う。

#### 一覧を書き換えられる権限の影響

**今、接続を決められる主体:**

| 書けるもの | 影響 |
|---|---|
| admin系のNamespaceの`kube-clusters` Secret（9か所） | そのサービスの接続先、CA、`tokenFile`を決める。kubeconfigは`exec`も指定できるので、Podでコマンドを実行できる。今は、反映にPodの作り直しが要る |
| project-adminの値（`clusters`）、ProjectのDBの`clusters`の行、project-adminそのもの | admin系の接続は変わらない。**iam-adminは、issuerとJWKSのURLを`ListClusters`から実行中に読む。** 登録済みのissuerのURLを差し替えると、そのissuerを名乗るトークンを、差し替えた鍵で検証する。Bindingを持つServiceAccountのWorkload Identityと、`ResolveProjectAgent`を偽れると考えられる。trust grantの同期は、同じ鍵をHydraにも登録する。URLは`http`も登録できる。**今の構成の性質で、本Phaseで増えるものではない。** コードを読んだ判断で、再現していない |

**扱い（2026-12-03に利用者が決めた）:** この主体はPlatformの管理者と同格の信頼境界の内側にあると明文化する（ADR-0147の更新）。加えて、iam-adminは`https`でない`jwks_url`のクラスタを無視する。開発用だけ`IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP`（Helmの`clusterJWKS.allowHTTP`）で許す。差し替え自体は防がない。登録後の変更不可や署名付きの設定は、採らなかった（DBを直接書ける主体には効かず、鍵の入れ替えの運用が重くなる）。

接続の項目（`api_server_url`、`oidc_issuer`、`jwks_url`、`arch`）を書くSQLは、起動時の同期（`Register`）だけである。Operatorと自動化のRPCは、状態、線、検査の記録、削除だけで、接続は書き換えられない。

**admin系が接続先を`ListClusters`から取る場合に、増える権限:**

- project-adminとProjectのDBを書ける主体が、9サービスのトークンの宛先を決められるようになる。
- クラスタBの宛先とCAを差し替えると、Bのaudienceのトークンが送られる。このトークンは本物のBで有効なので、有効期限（chartの既定は3,600秒）まで、そのサービスのBでの権限で使える。差し替えている間は、新しいトークンも届く。CAも同じ経路で配るなら、TLSでは防げない。CAは今は登録の項目に無く、DBに足す必要がある。
- audienceによる分離（6.6）は、クラスタをまたぐ使い回しを防ぐだけで、この経路は防がない。
- `default`を同じ扱いにすると、Platformのapiserver向けのトークンが外に出る。
- 一覧がkubeconfig全体を配る形にすると、`tokenFile`でPod内の別のファイルを送らせたり、`exec`でコマンドを実行させたりできる。

#### 接続情報の渡し方

| 案 | 内容 | 広がる権限 | 評価 |
|---|---|---|---|
| A（推奨） | 今の`kube-clusters` Secretを、ディレクトリとして読み直す。`<ID>.kubeconfig`が1クラスタ。環境変数の表をやめ、ディレクトリを指定する | 無し。書ける主体は今と同じで、**書き換えがPodの作り直し無しで効くようになる** | RBACもネットワークも変えない。9 chartは、すでにSecret全体を、キーもsubPathも指定せずにマウントしている |
| B | クラスタの一覧、URL、CAを`ListClusters`から取る | 上の節のとおり | ADR-0147の4の文面（一覧を`ListClusters`から取る）に沿う。CAの列、9サービス全部がproject-adminへ接続する設定と呼び出しの許可が要る。project-adminが止まっている間に起動したPodは、一覧を持てない |
| C | admin系がPlatformのapiからSecretを読み、監視する | admin系の9つのSAに、Platformのapiserverで自分のSecretを読む権限（今の9 chartにRBACは無い） | 反映は速いが、Aで足りる |

Aにする場合に満たすこと:

- ディレクトリが空、または読めない場合に、`default`だけの構成（今の「指定なし」）へ切り替えない。直前の一覧を保ち、指標とログに出す。
- 読み直しに失敗した場合も、直前の一覧を保つ。今のkubeconfigの中身は、起動時には検査されず、最初に使う時に読むので、rolloutも中身の誤りを止めていない。project-adminの一覧とiam-adminのCAは起動時に検査するので、**この2つは、rolloutで止まっていた誤りを、読み直しで止める必要がある。**
- 内容が変わったクラスタは、`Registry`のclient、REST設定、`RegistryTransport`のHTTP clientを捨てる。開いたままのログの配信は、切らなければ古い接続を使い続ける。
- 1クラスタから2クラスタになると、クラスタを指定しない呼び出しは、実行中にエラーになる（今は再起動の後に同じになる）。
- Secretの書き換えが反映されるまでは、kubeletの同期の分だけ遅れる（時間は測っていない）。レプリカごとに、切り替わる時刻が違う。

Aとは別に、kubeconfigから`exec`などを受け付けないようにすると、今より狭くできる。ただし、`kube-cluster-token-renewer`とKindが使う形式の確認が要る。

#### トークン

Aでも、projected tokenのままでは、クラスタを足すとPodの定義が変わる。

| 案 | 内容 | 広がる権限 | 評価 |
|---|---|---|---|
| 1 | 今のまま | 無し | クラスタを足すたびにrolloutが残る。接続の読み直しの効果は、URLとCAの入れ替えだけになる |
| 2（推奨） | これから使うクラスタIDを先に決め、chartの値（例: `kubeClusters.tokenClusterIDs`）に並べる。そのIDのトークンを、クラスタが無いうちから用意する | 各Podが、まだ無いクラスタ向けのトークンも持つ。そのaudienceを信頼するクラスタができるまで、どこでも受け付けられない（ワークロードのapiserverは、自分のaudienceだけを信頼する） | RBACを変えない。予備を先に用意する運用（ADR-0146）に合う。IDはテナントのホスト名にも使うので、先に決める必要がある。使い切ると、値を足すためのrolloutが1回要る |
| 3 | TokenRequest APIで、実行中に取る | 各admin系のSAに、自分の`serviceaccounts/token`の`create`（`resourceNames`で限定できる）。**RBACはaudienceを限定できない。** 侵害されたPodは、今でもPlatformのapiserver向けのトークンを持つ（chartは自動のマウントを無効にしていない）。増えるのは、Podに用意していないクラスタ向けも含む任意のaudience、`tokenExpirationSeconds`より長い有効期限（apiserverが許す範囲）、Podに結び付かず削除の後も残るトークンを作れることである。audienceはadmissionのポリシーで限定する必要がある | IDを先に決めなくてよい。Platformのapiserverへの経路と、権限の追加が要る。権限の限定の可否は、Kubernetesの仕様の理解で、実機では確かめていない |

案2と3のどちらでも、audienceは、サービス側かchartが`<接頭辞>-<ID>`から組み立て、接続情報からは受け取らない。

#### project-admin

| 案 | 内容 | 広がる権限 |
|---|---|---|
| ア（推奨） | 一覧をConfigMapのファイルにし、**内容が変わった時だけ**DBへ同期する | 無し（書くのは今と同じhelm） |
| イ | クラスタを登録するRPCを足す | RPCを呼べる主体が、接続の項目を書けるようになる。上の節のとおり、iam-adminの信頼に直結する |

アで、定期的に同期しないのは、反映の遅れているレプリカが、古い接続の項目を書き戻さないようにするためである。内容が変わった時だけ同期しても、反映の遅れている間に再起動した別のレプリカとの順序は、実装の時に確かめる。`WithConfiguredClusters`は、同じファイルを読む。古い一覧のレプリカが`clusters remove`を拒否するのは、安全な側である。

#### 認識の確認

「Platformの全サービスが認識するまで`ACTIVE`にしない」（ADR-0147の4）は変えない。新しいクラスタの追加は、今の`platform.recognition`（readyなPodの全部が`1`を出す）で確かめられる。**接続先やCAの入れ替えでは、古い接続のままでも`1`になりうる。** 読み込んだ接続の要約値を指標に足し、`join`と`verify`がそれを待つ必要がある。

#### 推奨と、決める必要があること

実装する場合は、接続はA、トークンは2、project-adminはアを推奨する。この組み合わせは、新しい権限もRPCも足さない。変わるのは、Secretの書き換えがPodの作り直し無しで効くことと、予約したIDのトークンが先にPodに載ることである。実装しなければ、どちらも起きないので、これが最も狭い。

一方で、得られる効果は上のとおり小さく、本書とTODOには、今のrolloutで困ったことを示す実測は無い。**実装の時期は、後回しを推奨する。** 決めるのは利用者である。

| 決めること | 選択肢 |
|---|---|
| 実装するか、いつか | **後回し（2026-12-01に利用者が選択）** |
| 接続情報の渡し方 | A / B / C。AとCは、ADR-0147の4の文面の変更が要る |
| トークン | 1 / 2 / 3 |
| project-adminの反映 | ア / イ |

実装する場合の順序（テストを先に書く）: `Registry`の読み直しと、変わったclientの破棄 → 起動時の一覧を受け取る処理を、呼ぶたびに読む形にする → 到達の指標と接続の要約値 → project-adminとiam-adminの読み直し → chartの値とトークン → `join`と`clusters remove`の待ち方 → Kindの`default`と`wl2`で確認。

#### 実装した範囲と残り（2026-12-04）

選んだ組み合わせ: 接続A、トークン2、project-adminア。

- 接続: `Registry`は`PLATFORM_KUBE_CLUSTERS_DIR`のディレクトリ（1クラスタ=`<ID>.kubeconfig`）を30秒ごとに読み直す。ファイルの内容（SHA-256）が変わったクラスタだけ、client・REST設定を捨てる。ファイルが消えたクラスタは外す。空・読めないディレクトリは、直前の一覧を保ってエラーとログに出す（`default`には戻さない）。起動時に1クラスタも無ければ起動を失敗させる。`workloadobs-admin`のHTTP clientは、kubeconfigの指紋が変わると作り直す。到達の指標は、外れたクラスタの系列を消す。
- 一覧を受け取る処理（クォータの報告、孤児の報告、イメージの利用、Environment/Projectの削除、Database/Functionの横断一覧、config GC）は、値の`[]string`でなく`func() []string`を受け取り、呼ぶたびに読む。
- トークン: chartの`kubeClusters.files`（ID→ファイル名）をやめ、`kubeClusters.tokenClusterIDs`（IDの一覧）にした。Secretの有無は`secretName`で決める。IDを先に並べると、そのIDのクラスタをSecretに足すだけで、Podの定義が変わらない。予備のIDは`join`と`clusters remove`の`--reserve-cluster-ids`で渡す。結合済みのIDと予備のIDは、`default`を先頭にID順で並ぶので、予備のIDが結合済みに変わっても値は変わらない。毎回同じIDを渡さないと、外れたIDの分だけPodの定義が変わる。
- project-admin: `clusters`の値はConfigMap（`project-admin-clusters`）のファイルになり、環境変数`PROJECT_ADMIN_CLUSTERS_FILE`が指す。30秒ごとに読み、内容が変わった時だけ`SyncClusters`する（運用者が設定した状態を書き戻さない）。解釈できないファイルは拒否して直前の一覧を保つ。同期に失敗した時は、次の周期で再試行する。`RemoveCluster`、`SetClusterState`、自動の切り替えが見る「設定済みの一覧」も、この一覧を呼ぶたびに読む。
- iam-admin: `IAM_ADMIN_CLUSTER_CA_FILE`を30秒ごとに読み、内容が変わった時だけ信頼するCAを入れ替える。解釈できないファイルは拒否して使っているCAを保つ。

残り:

- （2026-12-04に実装）`join`と`clusters remove`は、接続の要約値の注釈をやめた。到達の指標に`fingerprint`ラベル（そのプローブが使ったkubeconfigのSHA-256）を足し、`join`と`remove`は、全レプリカが渡したkubeconfigだけを読み込んだことをPrometheusで待つ。単体テストのみ。実機は未確認。`iam-admin`のCAの読み込みは指標が無く、待たない。
- 実機での確認（2026-12-04、Kind）: Secretの変更は、kubeletがファイルを書くまでに数秒〜80秒、指標に出るまでにさらに45〜60秒かかる。**レプリカごとに切り替わる時刻が違い**（2レプリカで最大約90秒、足す側と外す側で先に切り替わるPodが変わる）、`AwaitConnections`は全レプリカを待つ必要がある（2〜3分）。1クラスタ↔2クラスタの切り替え中に、クラスタごとに呼ぶ一覧の呼び出しは失敗しなかった。`Routed`のクラスタ未指定の経路（`ErrNoClusterInContext`）は、Projectを作った状態では未確認。OCIは未確認。
- orchestratorの`egressPortLimits`は、本節では扱わない（変えていない）。
