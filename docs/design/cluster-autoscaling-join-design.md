# ワークロードクラスタの自動スケールと作成 設計: 6.3 `join` の工程

[cluster-autoscaling-create-and-join-design.md](cluster-autoscaling-create-and-join-design.md)（6章）の6.3を分けたもの（約420行のため）。節番号と見出しは元のまま。6章の他の節（6.1 段階、6.2 設定ファイル、6.4 `verify` 以降）はそちらを参照する。

進捗: [cluster-autoscaling-implementation-todo](../todo/cluster-autoscaling-implementation-todo.md)

### 6.3 `join`の工程（案）

順序は、Phase 5の調査で確認して確定する。工程6以降の順序は、まだ確認していない。

**実装状況（2026-11-29）:** `minerva-operator clusters join -f <設定ファイル>`（`cli-operator/internal/clusters/join`）は、適用前の確認と工程1〜9を実行する（コマンドの通しの実行は、2026-11-30にKindで確認した。下の「Kindの開発スタックで通した確認」。素のクラスタと実機では未確認）。`distribution: k3s`のノードの設定は、2026-11-30に実装した（下の「k3sのノードの設定」。`guard.nodes`と工程2は、2026-12-02にコンテナの実際のk3sで確認した。`join`のコマンド全体と実機は未確認）。

| # | 工程 | 対象 |
|---|---|---|
| 1 | Namespace、cert-manager、DNS-01、テナント向けのワイルドカード証明書、Knativeなどの前提 | 新 |
| 2 | ワークロードのapiserverがPlatformのissuerを信頼する（そのクラスタ専用のaudience） | 新 |
| 3 | ネットワークの許可（Platformと新しいクラスタの双方向） | ネットワーク |
| 4 | mTLSのクライアント証明書とサーバーCAの配布 | Platform、新 |
| 5 | helmfileでコンポーネントを導入する（CRDとRBACを含む。bootstrapの前なので、Readyにならないリリースがある） | 新 |
| 6 | Platformに登録し（`STANDBY`）、admin系の接続情報とIAMのCAを追加して、rolloutする | Platform |
| 7 | クラスタ別の信頼済みSAとHydra clientを登録する（人のOperatorが実行する。4.4） | Platform、新 |
| 8 | helmfileをもう一度適用する | 新 |
| 9 | 接続済みのクラスタ（兼任の`default`を含む）のorchestratorに、新しい`egressPortLimits`を適用する | 既存 |

工程3の`mode: hook`の渡し方（2026-11-29、ADR-0147の更新。実装済み）: 引数なしで実行し、必要な許可の一覧（送信元、宛先、ポート）をJSONで標準入力に渡す。終了コード0は成功、それ以外は`join`の失敗で、上限は10分である。再実行で再び呼ばれうるので、フックは何度実行してもよいように作る。通ったことは`join`と`verify`が疎通で確かめる。JSONは次の形にする（2026-11-29に確定、ADR-0147の更新）。`from`と`to`は`platform`か`cluster:<ID>`（分離構成では`storage`と`nats`も）で、IPアドレスへの変換はフックが行う。

```json
{"clusterId":"w3","rules":[{"from":"cluster:w3","to":"platform","host":"api.example.com","port":6443,"protocol":"tcp"}]}
```

**実装の方針（2026-11-29、ADR-0147の更新）:** 工程はCLIの中でGoで実装し、helmfileは外部のコマンドとして呼ぶ（`wire.sh`は当面残る）。クラスタ固有の値（工程5の値。`wire.sh`では`lib.sh`の`mc_workload_values`が生成する）は、`join`が設定ファイルから生成して値ディレクトリに書き、利用者の上書きは別の層に置く。そのため、`workload.`、`hydra.`、`s3.`、`iam-authz.`、`otlp.<platform.domain>`の8002番というPlatformの入口の名前の付け方が前提になる。

**値ディレクトリの配置（2026-11-29に確定、ADR-0147の更新）:** helmfileの値の層は5つで、下ほど優先する。

| 層 | 環境変数 | `valuesDir`の中の場所 | 書く人 |
|---|---|---|---|
| ベース | `MINERVA_BASE_VALUES_DIR` | `base/` | 利用者 |
| 全クラスタ共通 | `MINERVA_VALUES_DIR` | `shared/` | 利用者 |
| 生成 | `MINERVA_GENERATED_VALUES_DIR` | `<ID>/generated/` | `join`（毎回ディレクトリごと作り直す） |
| クラスタの上書き | `MINERVA_CLUSTER_VALUES_DIR` | `<ID>/values/` | 利用者 |
| 初回導入の後 | `MINERVA_BOOTSTRAP_VALUES_DIR` | `<ID>/bootstrap/` | bootstrap |

- どのリリースも、各層の`_global.yaml`（あれば）を先に読み、次に各層の`<リリース>.yaml`を読む。全リリース共通の値（`global.storage.internalS3Endpoint`など）はここに置く。
- `wire.sh`は生成の層を使わず、クラスタ固有の値をこれまでどおりクラスタの層に書く。`wire.sh env`は`MINERVA_GENERATED_VALUES_DIR`を`unset`する。
- Platformの層は、クラスタと同じ`platform/{generated,values,bootstrap}`である。`base/`と`shared/`は、クラスタと共通である（工程6で実装）。
- `base/`と`shared/`は利用者が用意する。どちらかが無ければ、`join`は何も変更せずに失敗する（2026-11-29に決定・実装、ADR-0147の更新）。ディレクトリがあることだけを確かめ、中身は確かめない。chartの必須の値が欠けていると、工程5の`helmfile sync`で失敗する。たとえば`prometheus.yaml`の`alertmanager.receiver`（`type`と、`join`が作るSecretの名前`webhookSecret.name: alertmanager-webhook`）と、`victorialogs.yaml`の`image.tag`は、生成の層に無い（2026-11-29のオフラインの描画で確認。必須の値の全体は、まだ一覧にしていない。開発スタックの`stack-values`を`base/`にすると描画できる）。

**生成する値（2026-11-29に実装。`join`の工程5が書く）:** `cli-operator/internal/clusters/clustervalues`の`Render`と`WriteGenerated`である。対象は`mc_workload_values`と同じ9リリースで、同じ入力で同じ内容になることをテストする（`distribution: k3s`の場合）。

- `appsBaseDomain`は設定の`domain`から、Platformの宛先は`platform.domain`から作る。
- `distribution: existing`では、Traefikの公開の方法（Serviceの種類、`hostPort`、更新の方式）を生成せず、chartの既定（`LoadBalancer`）のままにする。ただし、ワークロードクラスタが外に公開しない`web`（平文のHTTP）、`workload`、`tenantnats`は、Serviceから外す（`expose.default: false`）。chartの既定のままだと、この3つも公開される（`helm template`で確認）。ほかの公開の方法が必要な場合は、利用者が`<ID>/values/traefik.yaml`に書く。到達は`verify`で確かめる。実際のクラスタでは確認していない。
- orchestratorの`config.egressPortLimits`（SEC-018）は、下の接続情報のアドレスから作る（`Inventory.EgressPortLimits`）。各ノードには80と443、Platformのノードには4222も許す。同じアドレスが複数あれば、ポートを合わせた1件にする（NATの内側など。orchestratorは、重なる制限があると起動しない）。この形の制限が、orchestratorの起動時の検証を通ることは確かめた。

**接続情報と、適用前の確認（2026-11-29に決定・判定を実装。ADR-0147の更新）:** 登録情報（`ListClusters`）に無いクラスタの情報は、値ディレクトリに置く。秘密は入れない。helmfileは、このファイルを読まない。

| ファイル | 内容 |
|---|---|
| `<valuesDir>/<ID>/connection.yaml` | `apiServerURL`（Platformから接続するURL）、`caData`（apiserverのCAの証明書のPEM。証明書以外は拒否する）、`publicAddresses`、`tenantDomain`、`distribution` |
| `<valuesDir>/platform/connection.yaml` | `domain`（Platformのドメイン）、`publicAddresses`、`defaultRunsWorkloads`（`default`がワークロードも動かすか。省略は拒否する） |

`platform/connection.yaml`は、あればこれが正である。設定ファイルの`platform.domain`か`platform.publicAddresses`が違えば、何も書かずに失敗して、両方の値を示す（アドレスの順序と表記の違いは同じとみなす）。Platformを変える場合は、利用者がこのファイルを直してから再実行する。

`LoadInventory`は何も変更せず、同梱の`default`を除く登録済みの全クラスタと、接続中のクラスタについて、このファイルがそろっていることを確かめる。登録済みのクラスタは、`apiServerURL`が登録と一致する必要がある。1つでも欠けていれば、不備をすべて示して失敗する。CAと公開アドレスが現在も正しいかは、分からない。`join`は、接続中のクラスタを除く全クラスタを同じ判定で確かめ、接続中のクラスタの分は設定ファイルから組み立てる（`PlanJoin`）。接続中のクラスタの`connection.yaml`は、工程6で、CAを接続先から読んで書く。

**接続情報だけを書くコマンド（2026-11-29に実装）:** `minerva-operator clusters record-connection -f <設定ファイル>`。何も適用しない。`join`を使わずに登録したクラスタ（Kindの`wl2`、`wire.sh`で接続したクラスタ）と、apiserverのCAの交換に使う。

- 登録済みで、`arch`が一致するクラスタだけを扱う。`apiServerURL`は、登録されているURLを書く。設定ファイルの`apiServerURL`が登録と違えば、何も書かずに失敗する。
- CAは`kubeconfigFile`から取る。そのCAで接続した先のissuerが登録と一致することを確かめ、別のクラスタのkubeconfigは拒否する。issuerが同じ登録がほかにもあると区別できないので、その場合は拒否して`--ca-file`を求める。システムのルート証明書に頼る、または検証を省くkubeconfigは拒否する。
- `--ca-file`を指定すると、そのPEMを書く。クラスタとは照合しない（出力にそう表示する）。
- クラスタのファイルは置き換える。Platformのファイルは、無い場合だけ作る。その場合は`--default-runs-workloads=true|false`が必須である。
- 全部が妥当な場合だけ書く。ほかのクラスタの生成の層は作り直さない。
- 確認（Kind、2026-11-29）: `wl2`（`ACTIVE`）で2つのファイルを書き、記録したCAが`wl2`のapiserverを登録のホスト名で検証できた。Platformのkubeconfigを`wl2`として指定するとissuerの不一致で拒否した。`defaultRunsWorkloads`が分からない場合と、Platformのドメインが違う設定も拒否した。

公開アドレスが増えると、既存の全クラスタの`egressPortLimits`が変わる。接続情報の`tenantDomain`と`distribution`、Platformのファイルの`domain`から、接続済みのクラスタの生成の層を作り直す（工程9）。

#### Kindの開発スタックで通した確認（2026-11-30）

`minerva-operator clusters join`を、稼働中の開発スタック（Platformは`minerva-dev`、接続先は`wl2`）に最後まで実行した。適用前の確認と全工程が合格し、稼働するPlatformへの工程6（11リリースの`helmfile sync`）と、兼任の`default`への工程9を含む。接続先は`stack.sh workload`で入れた`wl2`を接続し直したもので、素のクラスタからの接続ではない。

**開発スタックに合わせるための準備:**

| 対象 | 準備 |
|---|---|
| 値ディレクトリ | `platform/values/`は稼働中の`helm get values`から作り、`join`が生成する項目（`project-admin`の`clusters`と`defaultClusterUnused`、`kubeClusters`の3項目、`iam-admin`の`clusterCA.configMapName`）を除く。`wl2/values/`は稼働中の値をそのまま置き、生成の接続先を今のNodePortで上書きする。`base/`と`shared/`は空 |
| `wl2`のJWKS | `system:service-account-issuer-discovery`を`system:unauthenticated`に結び付け、登録の`jwks_url`を`<apiServerURL>/openid/v1/jwks`に変える（DBを直接変更） |
| mTLS | `traefik`の`minerva-workload-mtls`と`minerva-workload-client-ca`のSecretを削除する。CAの鍵が変わるので、他のワークロードクラスタがあると切れる |
| テナントの証明書 | `wl2`の`apps-wildcard`の`Certificate`と`CertificateRequest`を削除し、自己署名の`apps-wildcard-tls`を、cert-managerの注釈（`certificate-name`、`issuer-name`、`issuer-kind`、`issuer-group`）を付けて置く。cert-managerはこれをReadyと扱い、工程1の待ちが通る。DNS-01の発行は確かめていない |

実行の前に、稼働中の値との差を`helm template`で比べた。Platformの11リリースと`default`のorchestratorの違いは、`join`が生成する項目と、フックのJob（`helm get manifest`に含まれない）だけだった。工程6の適用前の確認は接続以外の値を見ないので、この比較は利用者が行う。

**結果:**

- `shared/`を外して実行すると、`guard.values-layers`で全工程が止まり、他の適用前の確認の結果だけを見られる。準備の前は、`cluster.jwks`、`guard.values`、`guard.platform-certificates`が不合格だった。
- 工程1の失敗が2回あった。1回目は、`wl2`のワーカーノードを起動し忘れて、cert-managerのwebhookに接続できなかった（確認の手順の誤り。直前の`preflight`は、ノードの状態がまだ`Ready`で合格した）。2回目は、ノードの起動直後の高負荷による`etcd`のタイムアウトである。どちらも、Platformは変更されず、再実行で続きから完了した。他に、port-forwardが切れて適用前の確認が不合格になった実行が1回ある（何も変更していない）。
- 完了の後、`ListClusters`の`wl2`は`ACTIVE`のままで、検査の合格は`jwks_url`の変更で無効になった。9リリースの全Podが`wl2`への到達を指標に出した。`identity.trust`が合格したので、iam-adminは`wl2`のJWKSをapiserverから直接取得して、`cluster-ca`で検証できている（兼任の`default`のCAを使う取得は、`default`がプロキシ経由のままなので確かめていない）。
- 接続済みの状態での再実行も全部合格した。mTLSのCAは変わらず、PlatformとワークロードのコンポーネントのDeploymentは世代が変わらなかった（変わったのはテナントのFunctionのDeploymentだけ）。
- 所要時間は、成功した実行が約12分、再実行が約13分だった（ホストの負荷が高い状態）。
- `verify`（`--probe-image`あり）は15項目のうち11項目が合格した。`registration`、`composition`の4項目、`isolation`、`end-to-end`、`monitoring`、`platform.recognition`、`identity.audience`、`identity.trust`である。`to-platform`の2項目は`*.minerva.example`の名前がKindに無く、`storage-ingress.entrance`は`localtest.me`がループバックを指す。`storage-ingress.volume`は、使った検査用のイメージがコードより古く、`unknown probe type "write"`で不合格になった（作り直していない）。何も記録されなかった。
- この方法で確かめていないもの: 生成した接続先（`<名前>.<platform.domain>`の8002、443、4222）での通信、接続済みのワークロードクラスタへの工程9、工程3の`hook`、工程7での新しいSAの作成とsecretの作り直し、工程の2〜9の途中の失敗。工程3は`--network-admitted`で確認を省いた。工程9は、両方の`publicAddresses`が`none`で、生成した制限が空だった。確かめたのは、描画の比較、`sync`、適用後の確認、rolloutの待ちで、制限が変わる適用ではない（制限が入る確認は、下の「工程9の実装」の2026-11-29の分だけである）。

**戻し方（同日に実行）:** Platformの12リリース（11リリースとorchestrator）と`wl2`の18リリースを、控えたrevisionに`helm rollback`した。project-adminが起動時に一覧を同期し直して、`wl2`の`jwks_url`が元に戻り、検査の合格の記録も有効に戻った。`helm rollback`で戻らないもののうち、`kube-clusters`、`cluster-ca`、Podの定義の注釈、工程4のmTLSのオブジェクト、工程1の発行者、テナントの証明書とDNSトークンなどのSecret、上の準備は、控えから手で戻した。工程1が適用し直したKnativeは、3つのConfigMapのデータだけを控えに戻した。上流のマニフェスト（`versions.env`の`knative-v1.23.0`。この行は追加から変わっていない）で適用したDeploymentやCRDは戻していない。実行前の`wl2`のKnativeの版は確かめていない。工程1が作ったNamespaceがあったかも確かめていない。Platformでは、`join`が作った`Certificate`を削除するとSecretも消えた。最後に、両クラスタの全リリースの値が控えと一致し、両クラスタが`VERIFIED`で、9リリースが両方に到達することを確かめた。

#### k3sのノードの設定（2026-11-30）

`distribution: k3s`では、`join`がSSHでノードを設定する。コマンドは`sudo`で実行し、ファイルの内容は標準入力で渡す。秘密をコマンドラインに置かない。単体テストは、送るコマンドを実際の`sh`で、一時ディレクトリと偽の`sudo`、`systemctl`、`k3s`に対して実行する。実際のk3sとSSHでの確認は、下の「実際のk3sでの確認」にある。

**適用前の確認（`guard.nodes`。読み取りだけ）:**

- 接続先のNodeの数が、`nodes`の数と同じである。漏れたノードは、非公開のイメージとテナントのイメージを取得できない。NodeとSSHの`host`の名前は対応するとは限らないので、数だけを比べる。
- 各ノードで、SSHとパスワードなしの`sudo`が使え、`uname -m`が`arch`と一致し、役割のsystemdのunit（`server`は`k3s`、`agent`は`k3s-agent`）が`active`である。
- `server`のk3sの設定（`config.yaml`と`config.yaml.d/*.yaml`。k3sの読む順）に、衝突する指定が無い。別のファイルを指す`authentication-config`、`--oidc-*`、`90-minerva-trust.yaml`より後のファイルが`+`なしで書く`kube-apiserver-arg`は拒否する。
- `server`のunitのコマンドライン（`systemctl show -p ExecStart`）にも、同じ指定の衝突が無い。k3sは、コマンドラインの引数を設定ファイルの引数の後に足すためである。`--config`と、unitの環境ファイルの`K3S_CONFIG_FILE`は、`join`が読むものと違う設定ファイルを使うので拒否する。unitの`Environment=`と、環境変数`K3S_*`のほかの指定は見ない。コマンドラインに同じ`authentication-config`があれば、drop-inは書かない。
- `registries.yaml`（`registryPullToken`がある場合）とcredential providerの`config.yaml`が、`join`の書いたもの（先頭の行で判別する）か、これから書く内容と同じである。利用者が書いたファイルは上書きしない。`wire.sh`で書いたファイルも、利用者のものと扱う。
- 拒否の理由には、ノードのファイルの内容を出さない（`config.yaml`はk3sのトークンを持つ）。

**工程2:** `server`、`agent`の順に、1台ずつ設定する。

| ノード | ファイル（`/etc/rancher/k3s/`の下。credential providerは`/var/lib/rancher/credentialprovider/`） |
|---|---|
| `server` | `platform-auth.yaml`（AuthenticationConfiguration。issuerはPlatformのもの、`discoveryURL`は`platform.apiServerURL`、CAはPlatformの`kube-root-ca.crt`、audienceは`<接頭辞>-<ID>`）。`config.yaml.d/90-minerva-trust.yaml`（`kube-apiserver-arg+`で`authentication-config`を足す。`+`が無いと、k3sは既存の一覧を置き換える。同じ指定が既に有効なら書かない） |
| 全ノード | `bin/registry-credential-provider`と`config.yaml`（`matchImages`は`registry.<platform.domain>`）。`registries.yaml`（`registryPullToken`がある場合。認証情報だけで、ミラーは書かない） |

- ファイルは、一時ファイルに書いてから置き換える。
- ファイルの内容のハッシュと、再起動の後に書く目印（`minerva-applied`）が一致するノードは、再起動しない。書き換える前に目印を消すので、再起動に失敗したノードは、再実行で再起動する。ファイルの権限の変化は見ない。
- 再起動の後、`server`は`k3s kubectl get --raw /readyz`、`agent`はunitが`active`になるまで待つ。
- 全ノードの後に、ノードが取得用のaudienceのトークンを要求できるRBAC（`minerva:node-pull-token-audience`）を接続先に適用する。
- `platform-auth.yaml`は、このインストールの専用のパスとして、無条件に書き換える。
- `service-account-issuer`と匿名のJWKSは変えない。`preflight`の`cluster.issuer`と`cluster.jwks`が、先に合格する必要がある。

**信頼の確認は、工程3の後に行う。** 接続先のapiserverは、`platform.apiServerURL`からPlatformの鍵を読むので、ネットワークの許可の前には確かめられない。工程2の`/readyz`の待ちは、許可の前でも終わる。kube-apiserverは、起動時にissuerの取得を待たず、非同期に再試行する（2026-11-30にv1.37.2のソースで確認。健全性を待つのは、動作中の設定ファイルの再読み込みだけである。2026-12-02にコンテナのk3sでも、Platformに届かない状態で再起動と`/readyz`の待ちが終わることを確認した）。許可の一覧の「クラスタからPlatformのapiserver」も、`k3s`では`platform.apiServerURL`にする。許可の後に、`preflight`の`cluster.trust`と同じ確認を、通るまで繰り返す。確認は、kubeconfigの先の1つのapiserverに対してだけ行う。`server`が複数の場合、他の`server`はファイルと再起動までの確認である。

#### 実際のk3sでの確認（2026-12-02）

**環境:** Debian trixieにsystemd、sshd、パスワードなしの`sudo`、`dbus`を入れた特権コンテナ2台（`server`と`agent`）に、公式インストーラ（`https://get.k3s.io`）で`v1.37.0+k3s1`（amd64）を入れた。Platformは`minerva-dev`で、`platform.apiServerURL`はkindネットワークのapiserverである。`ssh`は、ポートを指定する設定を足すラッパーを通した。CNIはk3sの既定で、CiliumとgVisorは入れていない。利用者の作業として、固有の`service-account-issuer`を`config.yaml`の`+`の無い`kube-apiserver-arg`に書いた。匿名のJWKSは、`ClusterRoleBinding`を足しただけで、通ることは確かめていない（`anonymous-auth=true`は指定していない）。非公開レジストリは、TLSとBasic認証の`registry:2`で、そのCAをノードの信頼ストアに入れた。

最初は`dbus`を入れず、`guard.nodes`が2台のunitを`active`でないと判定した。unitの状態はrootではないユーザーの`systemctl`で調べるので、D-Busが要る。一般的なサーバーOSには入っているので、コードは変えていない。

**実行の方法:** `preflight`は実際の依存で実行し、登録の一覧だけを空に差し替えた。`join`の`guard.secrets`、`guard.nodes`、工程2は、一時的なテストから呼んだ。**`join`のコマンドではない。**

| 確認 | 結果 |
|---|---|
| `preflight` | ノードの2項目、`cluster.nodes`、`cluster.storage`、`cluster.issuer`は合格。`cluster.trust`は`SKIP`。`dns`、`cluster.gvisor`、`cluster.cilium`は不合格（架空のドメインで、2つは入れていない）。`cluster.jwks`は`ClusterRoleBinding`を足す前に実行し、401で不合格だった。足した後は実行し直していない。403でなく401なので、匿名の要求が認証で拒否されていて、`ClusterRoleBinding`だけでは足りない可能性がある（推測。RUNBOOKは`anonymous-auth=true`も求めている） |
| `guard.nodes`の拒否 | 後ろのdrop-inの`+`の無い`kube-apiserver-arg`、利用者の`registries.yaml`、unitのコマンドラインの`oidc-client-id`（拒否の理由に値は出ない）、unitの環境ファイルの`K3S_CONFIG_FILE`、`role`の取り違え、ノードの記載漏れを拒否した。戻すと合格した |
| 工程2 | 2台を設定して再起動した。ファイルは`root`の600（providerの実行ファイルは755）で、`/etc/rancher/k3s`の直下に一時ファイルは残らなかった |
| `+`の追記 | 再起動後のkube-apiserverの引数に、利用者の`service-account-issuer`と`join`の`authentication-config`の両方がある |
| 信頼 | `application-admin`向けのPlatformのトークンが、`platform:system:serviceaccount:application:application-admin`になった |
| `registries.yaml` | ミラーを書かず認証情報だけで、2台とも非公開イメージを取得できた。工程2の前は`no basic auth credentials`で失敗した。`docker.io`の取得もできた |
| credential provider | kubeletに2つの引数が付いた。`registry.<platform.domain>`のイメージのPodで、2台とも1回呼ばれ、`kubelet_credential_provider_plugin_errors_total`は出なかった。このproviderはServiceAccountトークンが無いとエラーになる。レジストリの名前は架空で、取得は名前解決で失敗した |
| 変更の無い再実行 | どちらも再起動しない |
| トークンの差し替えと`agent`の再起動の失敗 | `ExecStartPre=/bin/false`で失敗させた。`server`は再起動済みで、`agent`の目印は無い。**unitが`active`でない間の再実行は、`guard.nodes`が拒否した。** 原因を除くとunitは`Restart=always`で起動し、再実行は`agent`だけを再起動した。その次の再実行は何も再起動せず、新しいトークンで取得できた |
| Platformに届かない`server`の再起動 | 工程2（再起動と`/readyz`の待ち）は終わり、トークンは拒否された。戻して再実行すると受け付けた |

**分かった制約:** `join`が書いたファイルが原因でk3sが起動しない場合も、再実行は`guard.nodes`で拒否される見込みである（そのようなファイルを使った確認はしていない）。先にunitを`active`にする必要がある（RUNBOOK）。

**確かめていないもの:** `cluster.jwks`の合格（k3sで要る指定を含む）、実機と仮想マシン、`server`が複数の構成、arm64、`join`のコマンドの通し実行と工程1・3〜9、Cilium、実際のPlatformのレジストリからのテナントのイメージの取得、`verify`。

#### `create`（2026-12-02）

`clusters create -f <設定ファイル>`は、`distribution: k3s`で`server`が1台のクラスタを、SSHで作る。agentと複数の`server`は、設定の読み込み（`clusterconfig.LoadForCreate`）が拒否する。

- **設定ファイル:** `create`が読むのは`id`、`arch`、`domain`、`distribution`、`nodes`、`kubeconfigFile`、`apiServerURL`だけである。Platform、secrets、valuesDirは`join`のもので、`create`の時点で無くてよい。`kubeconfigFile`は**`create`が書き出す先**で、無くてよい（あれば、他のユーザーが読めないこと）。2026-12-02に利用者が選択した（TODOのPhase 8）。
- **何を入れるか:** `pkg/k3snode`が持つ。k3sのconfig（`secrets-encryption`、`anonymous-auth=true`、ワークロードの固有のissuer）、containerdのテンプレート、RuntimeClass `gvisor`、Cilium（HelmChart）、匿名のOIDC発見のRBAC、gVisorとk3sの導入スクリプト。OCIのcloud-initも同じファイルを`file()`で読む。バージョンはdevクラスタ（`versions.env`）とOCI（`variables.tf`）と同じで、テストが一致を見る。
- **順序:** 読むだけの確認（`machine`、`k3s`、`kubeconfig`）が全部通ってから、書く（`install`）。確認は、SSHとsudo、`uname -m`が`arch`と同じ、Debian系（導入スクリプトがaptを使う）、ノードにある設定の状態、kubeconfigの有無である。
- **既にある設定:** `create`が書くパスに別の内容のファイルがあれば拒否する（内容は引用しない。tokenを含み得る）。k3sが動いていて、ファイルが足りなければ拒否する。k3sが動いていて、ファイルが同じなら導入を飛ばす。kubeconfigがあって、ノードがまだ作られていなければ、別のクラスタのものとして拒否する。
- **Readyの待ち:** ノードが1台で`Ready`（Ciliumが要る）、かつRuntimeClass `gvisor`があること。既定の待ちは10分である。
- **kubeconfig:** ノードの`k3s.yaml`の`server`を`apiServerURL`に直し、`O_EXCL`、600で書く。あれば、同じ内容のときだけ合格し、置き換えない。内容は出力に出さない。`apiServerURL`のホストは`tls-san`に入る。
- **再実行:** 各段階はノードの実際の状態を見る。導入が失敗した後（ファイルは書かれ、k3sは無い）は、続きから進む。

実際のコンテナでの確認（systemdとsshdを入れた特権のDebian trixieのコンテナ1台、amd64、Docker Desktop。`/var/lib/rancher`と`/var/lib/kubelet`はボリューム）:

| 確認 | 結果 |
|---|---|
| `create`の通し | `machine`、`k3s`、`kubeconfig`、`install`（k3s `v1.37.0+k3s1`、Cilium `1.20.2`、gVisor `20260921.0`）、`node is ready`、`write kubeconfig`が合格した |
| 書き出したkubeconfig | 600。ホストの`kubectl`で、ノードが`Ready`と見えた。RuntimeClass `gvisor`がある |
| gVisor（amd64） | `runtimeClassName: gvisor`のPodが`Succeeded`。`dmesg`は`Starting gVisor...`、`uname -r`は`4.19.0-gvisor`。cloud-initの注釈にあった「amd64では未確認」が、コンテナでは確認できた |
| 再実行 | `install`は`k3s runs already`、kubeconfigは同じで、内容は変わらなかった |
| 導入の途中の失敗 | 1回目は、コンテナのoverlayfsの制約でk3sが起動せず、導入が`ssh`の切断で失敗した（コンテナの問題。ボリュームで解決した）。**この失敗の後の再実行は、コンテナを作り直したので確認していない。** 単体テストでは確認した |

**コンテナ固有で、実機には無いはずの点:** nested overlayfsのため`/var/lib/rancher`をボリュームにした。Ciliumが`/sys/fs/bpf`のshared mountを要求したので、コンテナで`mount --make-rshared /`を実行した（実機はsystemdが行う）。

**確認していないもの:** 実機・仮想マシン、arm64、OS（Debian trixieのみ。Ubuntuは未確認）、`join`と`verify`への接続（`create`の後の通し）、`create`の導入が途中で失敗した後の実機での再実行、sshのホスト鍵の扱い（`known_hosts`に無いホストは、`BatchMode`で失敗する）。

#### 工程6を途中で失敗させた確認（Kind、2026-11-30）

`minerva-dev`の稼働中のPlatformに対して、一時的なテストから、適用前の確認`guard.platform-layers`と`guard.platform-connections`、続けて工程6の処理（実際の`helmfile sync`）を実行した（確認の後にテストは削除した）。**`join`のコマンドではない。** 工程6が変えるのはPlatformだけなので、`wl2`は停止したままで、CAは`wl2`のkubeconfigから、issuerは登録から渡した。開発スタックは`wl2`のJWKSをプロキシ経由で登録しているので、計画には、`join`が生成するURLに置き換えた登録を渡した（`guard.values`は実行していない）。値ディレクトリは稼働中のリリースの値から作った。描画と稼働中のマニフェストの違いは、`project-admin`のクラスタの一覧と、`iam-admin`の`cluster-ca`のマウントだけだった。

- `application-admin`の値に、不正なメモリ量を入れた。約20秒で失敗した。`config-admin`、`iam-admin`、`project-admin`は適用され、`application-admin`は`failed`、残りの7リリースはrevisionが変わらなかった。
- `kube-clusters`（9つのNamespace）と`cluster-ca`は、適用済みだった。接続の注釈と再起動は無く、全Deploymentは`Ready`のままだった。
- `project-admin`の起動時の同期で、`wl2`の`jwks_url`が新しい値になり、検査の合格が無効になった（状態は`ACTIVE`のまま）。
- 値を直して同じ処理を実行すると、11リリースの適用、再起動、登録の確認まで完了した（約40秒）。
- その後、`kube-clusters`を控えに戻し、11リリースを`helm rollback`し、`cluster-ca`を削除し、接続の注釈を外して再起動した。11リリースの値、`kube-clusters`、Podの定義の注釈は控えと一致し、`wl2`の`jwks_url`と検査の合格も戻った。この回は、失敗した直後の状態から直接は戻していない（直接戻す確認は下）。
- 上は登録済みの`wl2`の接続し直しである。インストールに新しいクラスタの場合は、下の2回目で確認した。
- 同じ日に、戻した状態の`wl2`（接続し直していない）に、現在のコードの検査用イメージで`verify`を実行した。15項目のうち12項目が合格し、前回イメージが古くて不合格だった`storage-ingress.volume`も合格した。不合格は、`to-platform`の2項目と`storage-ingress.entrance`で、理由は開発スタックの制約（`platform-ca`が無い、名前が無いかループバックを指す）である。1回目の実行は、ホストの高負荷で`default`のapiserverが再起動し、port-forwardが切れて、9分半で打ち切った。

**2回目（同じ日の夜）:** 同じ方法で、同じ失敗を2通り起こした。どちらも`wl2`は停止したままで、`join`のコマンドではない。事前に`helmfile template`の結果を稼働中のマニフェストと比べた。

直接戻す確認（`wl2`の接続し直し）:

- 失敗した直後に、再実行せずに戻した。控えた`kube-clusters`を`kubectl replace`で戻し（控えは`resourceVersion`などを除いたもの）、revisionが変わった4リリース（`failed`の1つを含む）を`helm rollback`し、`cluster-ca`を削除した。失敗の後に起動し直されていたのは、`helm rollback`で入れ替わる`iam-admin`と`project-admin`だけで、追加の再起動は要らなかった。
- 11リリースの値とマニフェスト、`kube-clusters`、`cluster-ca`が無いこと、Podの定義の注釈、`clusters`テーブルの全列（検査の合格を含む）が、控えと一致した。

インストールに新しいクラスタ（到達できない架空の`wlx`。値ディレクトリに`wl2`の接続情報も置いた。CAは使い捨てで、issuerとURLは存在しない名前）:

- 失敗の後、`wlx`は`STANDBY`・未検査で登録された。`kube-clusters`と`cluster-ca`は`wlx`を含めて適用済みだが、`wlx`を読むのは適用されたリリースだけである。その1つの`config-admin`は`minerva_kube_cluster_reachable{cluster="wlx"}`を0にして動き続けた。
- 適用されなかった`release-admin`は、`wlx`のキーが増えた`kube-clusters`のままで再起動できた。サービスが読むクラスタの一覧は、Deploymentの環境変数にある。
- 同じ手順で戻すと、再起動の確認に使った`release-admin`の注釈のほかは控えと一致した。**`wlx`の行は残った**（`clusters list`に出る）。確認の後、この行はDBから直接削除した。運用の手順ではない。

行が残っている間の影響:

| 対象 | 影響 | 確かめ方 |
|---|---|---|
| 別のクラスタの`join` | 値ディレクトリに`wlx/connection.yaml`が無いと、`guard.values`の中の計画が失敗する。あっても、`--connected-config`が無いと`guard.connected-clusters`が失敗する | `wl2`を接続し直す想定で、2つの失敗を実行した |
| 同上 | 設定ファイルを渡しても、`wlx`のkubeconfigでの接続、issuerの一致、稼働中のorchestratorが要る。通れば、`wlx`の接続はPlatformの値にもう一度入る | コードだけ |
| 別のクラスタの`verify` | `identity.audience`は、他の登録済みの全クラスタが401で拒否することを要る。接続できないクラスタがあると不合格になるので、合格を記録できない | コードと単体テストだけ |
| 予備の数え方 | 未検査の`STANDBY`は、目標の判定（`verified="true"`）に入らない | 指標で確認した。自動の切り替えが未検査を選ばないことは、単体テスト |
| IAM | クラスタの一覧は状態を問わないので、`wlx`のissuerも含まれ、信頼の同期は鍵の取得の失敗をエラーとして記録する。一覧は読み直すたびに置き換わる | エラーのログは確認した。置き換えはコードだけ |

`DRAINING`にしても、上の`join`と`verify`の条件は変わらない（コードだけ）。**接続先が生きていれば、原因を直した再実行で完了する。** 接続先を捨てる場合は、`clusters remove`で取り除く（6.8。この確認の後に作った）。

#### 適用前の確認と工程1〜5の実装（2026-11-29）

適用前の確認は、どれも何も変更しない。全部を実行して一覧にし、1つでも失敗すれば、どの工程も実行しない。

| 確認 | 内容 |
|---|---|
| `guard.repository` | `--repo`（既定はカレントディレクトリ）が、このリポジトリのチェックアウトで、`join`が読むファイルがある |
| `guard.values-layers` | `valuesDir`に`base/`と`shared/`がある |
| `guard.secrets` | DNSトークンと通知先が解決でき、通知先が`https`のURLである。値は表示しない |
| `guard.preflight` | `preflight`（6.7）に不合格が無い。工程2（信頼）の確認を含む |
| `guard.values` | 他の登録済みの全クラスタの接続情報があり、Platformのファイルと設定が食い違わない。ファイルが無ければ`--default-runs-workloads`が要る |
| `guard.endpoints` | Platformと接続先のkubeconfigを読め、apiserverのURLが`https`である |
| `guard.nodes` | `k3s`の場合だけ。下の「k3sのノードの設定」 |
| `guard.platform-layers` | `platform/values`と`platform/bootstrap`が、生成する項目を設定していない（工程6） |
| `guard.platform-connections` | 工程6の対象の11リリースが導入済みで、稼働中の接続を変えない（工程6） |
| `guard.connected-clusters` | 接続済みの全クラスタの設定ファイルがあり、内容とkubeconfigがそのクラスタのものである（工程9） |
| `guard.orchestrators` | 各orchestratorの適用が、`egressPortLimits`以外を変えず、稼働中の制限を外さない（工程9） |
| `guard.platform-certificates` | Platformにcert-managerがある。工程4で上書きになるものが無い（`Certificate`が無いのに、そのSecretがあれば拒否する）。既存のサーバー証明書があれば、必要な名前をすべて含む |

| 工程 | 実装 |
|---|---|
| 1（`prerequisites`） | `prereqs.sh`の`prereqs_workload`と同じ内容をGoで行う。Namespace、cert-manager（`helm upgrade --install`）、DNS-01の発行者とトークン、独自ドメインの発行者、テナント向けのワイルドカード証明書、通知先のSecret、4つの仮のclient secret（**既にあれば変えない**）、Knative（上流のマニフェストを取得して適用する。こちらの設定は`minerva-faas`の名前で適用し、上流の再適用で消えないようにする）。最後に、ワイルドカード証明書がReadyになるのを待つ |
| 2（`trust`） | `existing`は変更しない。apiserverの設定は利用者の作業で、`guard.preflight`が確かめる。`k3s`は、下の「k3sのノードの設定」 |
| 3（`network`） | 下の許可の一覧を作る。`hook`は実行し、`manual`は一覧を表示して、端末なら確認を求める。端末でなければ、`--network-admitted`を付けて再実行する。**通ったかどうかは、この工程では確かめられない**（接続先の中から通信するものが、まだ無い） |
| 4（`mtls`） | `workload-mtls.yaml`のうち、**追加するクラスタのクライアント証明書だけを適用し、全クラスタが共有するもの（2つのCA、発行者、サーバー証明書など）は、無い場合に作るだけで変えない**（下の注）。クライアント証明書とサーバーCAを、接続先の2つのSecretと4つのNamespaceのConfigMapに配る。CAの鍵はPlatformから出ない |
| 5（`components`） | Platformのファイルが無ければ書き、生成の層を作り直し、足りないchartの依存を取得して、`workload-cluster.yaml.gotmpl`を5つの層の環境変数で適用する |

工程は、どれも同じ内容を何度適用してもよいように作った。再実行は、進み具合の記録を使わず、最初の工程から適用し直す。Kubernetesのオブジェクトはserver-side applyで適用し、手作業（`kubectl`）で作られた項目も引き継ぐ。例外は、仮のclient secretと、Platformの共有の証明書で、無い場合に作るだけである。

**共有の証明書を上書きしない理由:** cert-managerは1.18から`rotationPolicy`の既定が`Always`で、`Certificate`の定義が変わると、新しい鍵で発行し直す。2つのCAの`Certificate`は`rotationPolicy`を指定していない。稼働中のPlatformのCAの定義がマニフェストと違う状態で上書きすると、CAの鍵が変わり、接続済みの全クラスタが切れる（2026-11-29にKindで、CAの定義を変えると鍵と証明書が変わることを確認した）。マニフェストの共有の部分を変えても、`join`は反映しない。Platformのドメインを変える場合と合わせて、利用者が手で反映する。マニフェストのCAは有効期限が10年で、更新のときにも鍵が変わる（今回は変えていない）。

`deploy/dev/cluster/workload-mtls.sh`のように、`Certificate`を使わずにSecretだけを置いたPlatformは、`guard.platform-certificates`で拒否する。Kindの開発スタックのPlatformに`join`を使うには、この2つのSecretを削除して、工程4に作らせる（下の「Kindの開発スタックで通した確認」。開発用のスクリプトは変えていない）。

許可の一覧は次のとおりである。`from`と`to`は`platform`か`cluster:<ID>`である。専用のStorageクラスタとNATSクラスタがある構成では、そのクラスタの入口の`to`が`storage`と`nats`になる（[分離構成の設計](cluster-join-dedicated-data-clusters-design.md)）。

| 向き | 宛先（ポート） |
|---|---|
| クラスタ → Platform | Platformのapiserver（kubeconfigのURL）、`workload.`・`hydra.`・`iam-authz.`・`otlp.`・`s3.<platform.domain>`（8002）、`api.`・`registry.`・`s3.<platform.domain>`（443）、`nats.<platform.domain>`（4222） |
| Platform → クラスタ | 接続先のapiserver（`apiServerURL`） |

接続先のapiserverの宛先は`apiServerURL`である（2026-11-29に、実行する端末のkubeconfigのURLから改めた）。Platformのapiserverの宛先は、実行する端末のkubeconfigのURLのままで、クラスタから別の名前で接続する構成や、kubeconfigがトンネル（`127.0.0.1`など）を指す場合は、正しくない。

**確認（Kind、2026-11-29）:** 使い捨ての単一ノードクラスタ（接続先とPlatformを兼ねる）で、工程1と4の処理を実行した（コマンドではなく、一時的なテストから）。ACMEのサーバーは到達できないURLにした。ワイルドカード証明書の待ち以外は成功し、クライアント証明書とサーバーCAが配られた。再実行は競合なく通り、証明書は再発行されず、書き換えたclient secretと、Knativeの3つのConfigMapの設定は残った。**`join`のコマンドの通しの実行、適用前の確認の実機での動き、工程3と5は、実際のクラスタでは確かめていない**（単体テストだけ）。稼働中の開発用クラスタ（`minerva-dev`、`wl2`）は、helmfileの値で上書きされるので、対象にしなかった。同じ日に、共有の証明書の扱いを直した後、別の使い捨てクラスタで`guard.platform-certificates`と工程4を確認した。cert-managerが無い、Secretだけがある、サーバー証明書の名前が足りない、の3つは拒否した。CAの定義が違う状態で工程4を再実行しても、CAは変わらなかった。

#### 工程6の実装（2026-11-29）

工程6（`platform`）は、次の順に行う。再実行は最初から適用し直す。

1. 接続先のkubeconfigからCAを、接続先からissuerを読み、`<valuesDir>/<ID>/connection.yaml`を書く。
2. `<valuesDir>/platform/generated/`を作り直す（`clustervalues.RenderPlatform`）。
   - `project-admin.yaml`: `defaultClusterUnused`（`defaultRunsWorkloads`の否定）と、`default`を含む全クラスタの`clusters`。接続中以外のクラスタと`default`は、**登録されている値のまま**にする（接続の項目が変わると、検査の合格が無効になる）。接続中のクラスタは、`apiServerURL`、接続先のissuer、`<apiServerURL>/openid/v1/jwks`にする。線は、初めて登録するときだけ、設定ファイルの値を書く。
   - 9リリースの`kubeClusters`（`secretName`、`tokenAudiencePrefix`、`files`）。`defaultRunsWorkloads`が`true`なら、`default`（Pod自身のServiceAccountで接続するkubeconfig）を残す。
   - `iam-admin.yaml`: `clusterCA.configMapName: cluster-ca`。
3. 9つのNamespaceのSecret `kube-clusters`と、ConfigMap `iam/cluster-ca`（全ワークロードクラスタのCA。`defaultRunsWorkloads`が`true`なら、Platformの`iam/kube-root-ca.crt`のCAも含める）を、server-side applyする。kubeconfigは、トークンのファイルを指し、資格情報を持たない。`stringData`は使わない（server-side applyで削除できないため）。
4. 対象の11リリースだけを、`platform-cluster.yaml.gotmpl`の`sync`で適用する（`-l name=<リリース>`を11個。`needs`は選ばれない。2026-11-29に決定、ADR-0147の更新）。chartは`--repo`のチェックアウトのものを使う。
5. 11リリースのrolloutの完了を待ち、9リリースの全レプリカが、渡したkubeconfigを読み込んだことを待つ（2026-12-04。以前は、`iam-admin`と9リリースのPodの定義に要約値の注釈（`minerva.io/cluster-connections`）を付けて再起動させていた。6.9）。読み込みの確認は、到達の指標`minerva_kube_cluster_reachable{cluster,fingerprint}`の`fingerprint`（kubeconfigのSHA-256）を、PlatformのPrometheus経由で読む。各Podが、渡したクラスタと指紋の組だけを出していること（外したクラスタが残っていないこと）を、`PollInterval`で`WaitTimeout`まで繰り返す。残るクラスタが無いときは、サービスが直前の一覧を保つので待たない。`iam-admin`のCAと`project-admin`の一覧には指標が無い。工程6が`project-admin`の登録を確かめ、CAは`verify`の検査に任せる。
6. `ListClusters`を読み、接続中のクラスタが`apiServerURL`と`arch`のとおりに登録され、他のクラスタの接続の項目が変わっていないことを確かめる。

**適用前の確認（工程6の分）:** 工程6は、全クラスタの接続を作り直す。値ディレクトリが実態より古いと、稼働中の接続が切れるので、次を拒否する。

- `defaultRunsWorkloads`が`true`で、`platform/values`か`platform/bootstrap`の`orchestrator`が`config.egressPortLimits`を設定している（工程9）。
- `platform/values`か`platform/bootstrap`が、`project-admin`の`clusters`と`defaultClusterUnused`、`kubeClusters`の`secretName`、`tokenAudiencePrefix`、`files`、`iam-admin`の`clusterCA.configMapName`を設定している（生成した値より優先されるため）。`base/`と`shared/`は、生成の層より下なので調べない。
- 11リリースのどれかのDeploymentが無い（Namespaceと、PodのServiceAccountで特定する）。
- 稼働中のDeploymentが、接続済みのクラスタに送るaudienceが、`--audience-prefix`から作るものと違う。
- 稼働中の`kube-clusters`に、生成する一覧に無いキーがある。または、キーの接続先かトークンのファイルが違う（token-renewerや長期トークンで接続しているクラスタを、projected tokenに置き換えない）。
- `PlanJoin`（`guard.values`）: 接続中のクラスタが、別の`apiServerURL`か、導出と違う`jwks_url`で登録されている。別のクラスタが同じ`apiServerURL`で登録されている。`defaultRunsWorkloads`が`false`なのに、`default`に予約がある。

**確かめないこと:** 対象の11リリースの、接続以外の値が値ディレクトリにそろっていること（利用者の前提。`sync`はリリースの値を置き換えるので、bootstrapが書いたclient IDが`platform/bootstrap`に無いと失われる）。`cluster-ca`は`connection.yaml`だけから作り直すので、手で足したCAは消える。apiserverの証明書が`apiServerURL`のホストを含むこと。

**確認（2026-11-29）:**

- 単体テスト（偽のクラスタと、偽の外部コマンド）で、順序、再実行、拒否の各条件を確かめた。
- 生成した値は、project-adminの`ParseClusters`が受け付け、`helm template`で、各chartが各クラスタのaudienceとトークンのパスを描画することをテストした。11リリースを、5つの層を指定した`helmfile template`で描画し、Deploymentを、NamespaceとServiceAccountで1つに特定できることを確かめた。
- 使い捨てのKindクラスタで、Secretの配布、注釈、rolloutの待ちの処理を実行した（一時的なテストから、`helm`で入れた確認用のDeploymentに対して）。`kubectl apply`で作ったSecretを引き継ぎ、書かなくなったキーが消えた。注釈は、`helm upgrade`の後も残った。匿名のJWKSは、既定では拒否され、ClusterRoleの結び付けの後は読めた。
- この時点では、工程6を稼働するPlatformに対して実行していなかった。2026-11-30にKindで`helmfile sync`まで実行した（上の「Kindの開発スタックで通した確認」）。

#### 工程7と8の実装（2026-11-29）

工程7（`trusted-services`）は、`bootstrap.sh`の`bootstrap_workload_sa`と同じ4つのSAを扱う。

| SA | サービス名 | サービスグループ | client secretを置くSecret | client IDを書く値（`<ID>/bootstrap/`） |
|---|---|---|---|---|
| `database-backup-credentials-<ID>` | なし | `database` | `database/database-admin-hydra-client` | `database-backup-credentials`の`hydra.clientID` |
| `build-controller-<ID>` | `build-<ID>` | `build` | `build/build-hydra-client` | `build-controller`の`hydra.clientID`と`config.registryToken.clientID` |
| `orchestrator-<ID>` | なし | `orchestrator` | `paas-system/orchestrator-notification-hydra-client` | `orchestrator`の`notification.hydraClientID` |
| `function-trigger-dispatcher-<ID>` | なし | `function` | `function/function-trigger-dispatcher-hydra-client` | `function`の`dispatcher.hydra.clientID` |

- 最初に`WhoAmI`で実行者を調べる。人のOperatorでなければ（信頼済みSAは`PERMISSION_DENIED`になる）、IAMには何も書き込まない。それ以外のエラーは、失敗にする。
- SAごとに、作成か検索、client secretの保存、信頼の登録、client IDの書き込みの順に行う。**登録は毎回行う**（同じ内容の登録は上書きになる）。client IDは登録の後に書くので、値にclient IDがあるSAは、`join`が登録を終えている。
- client secretは一度しか表示されない。クラスタのSecretが仮の値でなく、`<ID>/bootstrap`か導入済みのリリースの値がそのclient IDを持てば、そのまま使う。持たなければ、作成の直後は返されたsecretを使い、既存のSAは作り直す。リリースが無い場合を除き、リリースを読めなければ失敗する（`bootstrap.sh`と同じ。6.5）。
- 人でない実行者は、4つ全部で、Secretが仮の値でなく、`<ID>/bootstrap`にclient IDがある場合だけ通過する。**登録は確かめ直さない**（一覧の取得は人のOperatorが要る）。結果の表示にもそう出す。登録後に信頼を取り消しても、この工程では分からない。
- ファイルの他の項目は残す。コメントは残らない。

**確認（2026-11-29）:** 単体テストのほかに、Kindの`wl2`に対して、一時的なテストから工程7と、工程8の注釈の処理を実行した（secretの作り直しと、SAの新規作成は、エラーにした）。`bootstrap.sh`で作った4つのSAは、サービス名とグループが上の表のとおりで、登録し直しても登録の日時は変わらなかった。値ディレクトリは空で、client IDは導入済みのリリースだけが持っていたが、secretは作り直されず、client IDが`<ID>/bootstrap`に書かれた。4つのDeploymentに注釈が付いて再起動し（負荷が高く、古いPodの終了が遅れて、1回目は3分の待ちが時間切れになった）、もう一度適用しても世代は変わらなかった。**新しいSAの作成、secretの作り直し、自動化の資格情報での実行、工程8の`helmfile sync`は、実機で確認していない。**

工程7の後に、`cache-sync`工程が入る（[ADR-0151](../adr/0151-workload-cluster-pull-through-cache-with-zot-sync-and-containerd-mirror.md)）。クラスタのpull-throughキャッシュ用に通常のServiceAccount `registry-cache-sync-<id>`を作り、`JoinServiceGroup`で`registry-controllers`に入れ、資格情報をクラスタの`registry-cache/registry-cache-sync-credentials`に書く。信頼済みには登録しない。再実行ではシークレットを回さない。人のOperatorでない実行者は、資格情報が既にあるときだけ通る。

工程8（`components-again`）は、工程5と同じhelmfileをもう一度適用する。secretだけが変わった場合はPodの定義が変わらないので、4つのDeploymentに、client secretのSecretの`resourceVersion`を注釈（`minerva.io/client-secret-version`）で付ける。Secretが変わっていなければ、再実行しても再起動しない。helmfileが待たないリリース（build-controllerなど）があるので、4つのDeploymentのrolloutの完了を待つ。

#### 工程9の実装（2026-11-29）

orchestratorの`config.egressPortLimits`は全クラスタのノードの公開アドレスに依存するので、クラスタを追加すると、接続済みの全クラスタで変わる。工程9（`existing-clusters`）は、接続済みの各クラスタの生成の層を作り直し、`orchestrator`のリリースだけを`helmfile -l name=orchestrator sync`で適用する。

- 接続済みのクラスタの設定ファイルを、`--connected-config`で全部指定する（ADR-0147の更新）。読んで検証するのは、`id`、`arch`、`domain`、`distribution`、`kubeconfigFile`、`apiServerURL`、`publicAddresses`、`valuesDir`だけである（2026-11-30。`clusterconfig.LoadConnected`）。ほかの節は、無くても、秘密の参照が解決できなくてもよい。綴りを誤ったキーは拒否する。
- 兼任（`defaultRunsWorkloads: true`）では、`default`のorchestratorも適用する（2026-11-29に決定、ADR-0147の更新）。helmfileは、1クラスタ兼用の`helmfile.yaml.gotmpl`で、値の層は`platform/`である。`platform-cluster.yaml.gotmpl`には、orchestratorが無い。`join`が生成するのは`platform/generated/orchestrator.yaml`の`config.egressPortLimits`だけで、工程6が書き、工程9が適用する。ほかのorchestratorの値は、利用者のものである。
- 順序は、`default`（兼任の場合）、続けてIDの順である。
- 適用の後に、Deploymentの`PLATFORM_EGRESS_PORT_LIMITS`が適用した値であることを確かめ、rolloutを待つ。helmfileは、selectorが何にも一致しなくても成功するためである。

**適用前の確認（工程9の分）:** 値ディレクトリが実態より古いクラスタ（手作業で接続したものなど）に適用すると、client IDなどが失われる。そのため、何かを変える前に、次を確かめる。工程9の適用の直前にも、同じ比較を繰り返す。

- 設定ファイル: 対象のクラスタと過不足が無い。`arch`と`apiServerURL`が登録と、`domain`、`publicAddresses`、`distribution`が`connection.yaml`と一致し、`valuesDir`が追加するクラスタのファイルと同じである。kubeconfigの先のissuerが、登録と一致する。
- `helmfile template`の結果と稼働中のDeploymentで、コンテナの`image`、`command`、`args`、`envFrom`、`env`の違いが`PLATFORM_EGRESS_PORT_LIMITS`だけである。生成の層は一時ディレクトリに書いて描画し、値ディレクトリは変えない。エラーには、違う項目の名前だけを出し、値は出さない。
- 接続中のクラスタも含め、`<ID>/values`と`<ID>/bootstrap`が`config.egressPortLimits`を設定していない（生成した値より優先されるため）。
- 稼働中の制限の範囲が、すべて新しい制限に含まれる。制限が外れたアドレスは、全ポートに届くようになる。ノードのアドレスが無くなった場合は、利用者が先にそのorchestratorを制限なしで適用する。

**接続し直すクラスタ自身（2026-11-30）:** `join`の対象のクラスタにorchestratorがあれば、稼働中の制限も、新しい制限に含まれることを確かめる（`guard.orchestrators`）。比べるのは制限だけで、ほかの項目は、工程5で変わってよい。Deploymentが2つ以上ある場合と、読めない場合は、拒否する。比べる相手（接続済みの他のクラスタと兼任の`default`）が無い構成でも、アドレスが消えた指定を拒否するためである。ノードの追加は、そのクラスタの`publicAddresses`にアドレスを足して`join`を再実行する（単体テストだけで確認。手順はRUNBOOK）。

**制約:** 比べるのはコンテナの項目だけで、`sync`はchart全体を適用する（`--repo`が導入済みの版であることは、工程6と同じく利用者の前提）。停止しているクラスタが1つでもあると、追加できない（クラスタの撤去は未決）。工程9の途中で失敗すると、新しいクラスタは登録済み（`STANDBY`）で、一部のorchestratorだけが新しい制限になる。残りのクラスタのテナントは、ネットワークが通す範囲で、新しいクラスタのノードの全ポートに届く。再実行で続きから適用する。

**確認（Kind、2026-11-29）:** `minerva-dev`の`default`（兼任）で、一時的なテストから工程9の処理を実行した（コマンドではない）。orchestratorは、先に現在のコードのイメージに入れ替えた。値ディレクトリは、稼働中のリリースの値から作り、アドレスは文書用の`203.0.113.x`を使った。

- 実際の`helmfile template`と稼働中のDeploymentの比較は通り、client IDを変えた値は、`ORCHESTRATOR_HYDRA_CLIENT_ID`が違うとして拒否した。
- `sync`の後、既存の12個の環境Namespaceの`allow-egress-port-limited`に2件の制限が入り、`allow-egress-internet`の`except`に2つのアドレスが入った。再実行も成功した。
- 稼働中の制限を1つ外す指定は拒否した。確認の後、`helm rollback`で戻し、制限は無くなった。
- ワークロード用の`helmfile`は、クラスタを使わずに同じselectorで描画できることだけを確かめた。**接続済みのワークロードクラスタへの適用、設定ファイルの確認、`join`のコマンドの通しの実行は、実機で確認していない**（単体テストだけ）。通信の制限の効き方（Cilium）は、上の確認の範囲のままである。
- 兼任で`cluster-ca`に足すCAは、`kube-root-ca.crt`を読めることだけを確かめた。このCAを使うJWKSの取得は、実機で確認していない（開発用の`default`のJWKSはHTTPのプロキシ経由）。

**CRDとRBACの導入（5）を、Platformへの認識（6）より先にする。** 準備ができていないクラスタをadmin系に認識させると、クラスタを横断する読み取りがそのクラスタで失敗する。`ReconcileQuota`は全クラスタを読めたときだけ報告する決まりなので、クォータの照合も止まりうる。工程6より後で失敗して放置されたクラスタが他の処理に与える影響はPhase 6で確認し、取り外しの手順をRUNBOOKに書く。

**Ciliumでの`egressPortLimits`の効き方（Kindの`wl2`で確認、2026-11-29）:** Cilium 1.20.2、`policy-cidr-match-mode`は未設定（既定）。使い捨てのPodに標準の`NetworkPolicy`を付けて、TCPの接続を調べた。

| 宛先 | 許可なし | `ipBlock`（/32とポート）で許可 | `ipBlock` `0.0.0.0/0`で許可 |
|---|---|---|---|
| 自分のクラスタのノードのアドレス（同じノード、別のノード） | 拒否 | **拒否** | **拒否** |
| 自分のクラスタの別のノードの`hostPort` | 拒否 | **拒否** | **拒否** |
| クラスタの外のアドレス | 拒否 | 許可 | 許可 |

- 他のクラスタのノードは「クラスタの外」なので、`egressPortLimits`は想定どおりに働く。
- 自分のクラスタのノードに付いているアドレスは、`ipBlock`では開かない。テナントから公開していないポート（apiserver、kubelet）に届かないが、公開する80と443にも届かないと考えられる（80と443そのものでは試していない）。同じノードの10250は、`CiliumNetworkPolicy`の`toEntities: [host, remote-node]`で開いた。
- ノードに付いていない公開アドレス（クラウドのNATや外部のLB）は、Ciliumがノードと認識しなければクラスタの外の扱いになると考えられる。この形は確認していない。

OCIの構成の`egressPortLimits`は、全ノードの公開アドレスに依存する（工程9）。他の環境で何が必要かは、ネットワークの構成による。

#### SEC-018: 自分のクラスタのノードの80と443への対応（2026-12-01。案Cとコントローラへの許可に決定）

Cilium 1.20の公式文書を読んだ。**この節の調査では、設定を変えていない。** 後の測定は、下の「80と443の測定」にある。出典は、[Layer 3 policy](https://docs.cilium.io/en/v1.20/security/policy/layer3/)、[Kubernetes NetworkPolicy](https://docs.cilium.io/en/v1.20/network/kubernetes/policy/)、[Helm reference](https://docs.cilium.io/en/v1.20/helm-reference/)である。

**文書に書かれていること:**

- 既定では、CIDRの指定はクラスタ内のもの（PodとNode）に一致しない。標準の`NetworkPolicy`の`ipBlock`も同じである。上の表の観察と一致する。
- `policy-cidr-match-mode`（Helmの`policyCIDRMatchMode`）に`nodes`を指定すると、`ipBlock`でNodeのアドレスを指定できる。各エージェントがNodeごとの識別子を持つので、メモリは1000ノードで約1MB増える。
- この機能はベータで、多くの構成では無効のままにすることが推奨されている。指定できる値の説明は、文書の間で食い違う（Helm referenceは`nodes`だけ、他は`pods`も）。
- `toEntities`の`host`は自分のノード、`remote-node`は他のノードである。文書の「接続したクラスタ」のノードを含むという記述は、CiliumのCluster Meshのことと読める。minervaの`join`で追加したクラスタはCluster Meshではないので、そのノードは含まれないと考えられる（未確認）。`CiliumNetworkPolicy`の指定で、標準の`NetworkPolicy`の例は無い。

**文書に書かれていないこと:** NodeのInternalIPと公開アドレスの扱いの違い、自分のノードに効くか、`except`を持つ`0.0.0.0/0`の許可が`nodes`でどうなるか。

**このリポジトリでの過去の観察:** `policyCIDRMatchMode=nodes`でも、kube-apiserverへの`ipBlock`は一致しなかった（[ADR-0116](../adr/0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)、Kind）。別のクラスタのNodePortに、Podの無いノードを経由して入る場合も効かなかった（[multi-cluster-helm](../todo/multi-cluster-helm-implementation-todo.md)）。

| 案 | 内容 | 影響と未確認 |
|---|---|---|
| A: 変えない | 制限として扱う | 拒否の側に倒れる。テナントは、自分のクラスタの公開する80と443（同じクラスタの別のApplicationの公開URL）に届かないと考えられる。80と443そのものは未確認 |
| B: `policyCIDRMatchMode=nodes` | 今の`egressPortLimits`が、自分のクラスタのノードにも一致するようになると考えられる | ベータである。調査の時点では`allow-egress-internet`の`0.0.0.0/0`もノードに一致すると推測したが、下の測定では一致しなかった。ノードを含む狭い範囲の許可は一致する。全ワークロードクラスタのCiliumの設定が前提になる |
| C: `CiliumClusterwideNetworkPolicy` | テナントのPodに、`toEntities: [host, remote-node]`のTCPの80と443だけを許可する | 標準の`NetworkPolicy`は変えず、他のポートは閉じたままである。プライベートのアドレスも含めて、そのクラスタの全ノードの80と443が開く（そこで待ち受けるものは、環境ごとに確かめる）。テナントの隔離をCiliumに依存させる範囲が増える（[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)のAlternative 2は退けている）。Ciliumが前提の許可は、FunctionのgatewayとDatabaseで既に使っている。確認したのは10250だけで、80と443、`hostPort`への効果は未確認である |

`nodes`を指定しただけで、他の許可の対象が変わるのはBだけである。NATや外部LBの公開アドレスのように、ノードに付いていないアドレスは、どの案でも変える必要が無いと考えられる（未確認）。

**80と443の測定（Kindの`wl2`、2026-12-01）:** Cilium 1.20.2、`kube-proxy-replacement=true`で、`policy-cidr-match-mode`は変えていない。使い捨ての2つのNamespaceで測り、確認の後に削除した。待ち受けは2種類である。`hostPort`の80と443を持つPod（workerノード。ワークロードのTraefikに相当）と、80を待ち受ける`hostNetwork`のPod（control-planeノード。PlatformのCaddyに相当）である。クライアントは両方のノードに置き、egressを全拒否した上に次の許可を足した。ノードのアドレスはKindのプライベートアドレスで、公開アドレスでは測っていない。

| 宛先 | クライアントの場所 | A: `ipBlock`の80と443 | C: `toEntities`の80と443 | バックエンドのPodへの許可だけ | Cとバックエンドの許可 |
|---|---|---|---|---|---|
| `hostPort`の80と443 | 同じノード | 拒否 | **拒否** | 許可 | 許可 |
| `hostPort`の80と443 | 別のノード | 拒否 | 許可 | **拒否** | 許可 |
| `hostNetwork`の80 | 同じノード、別のノード | 拒否 | 許可 | 拒否 | 許可 |
| ノードの10250と6443 | 同じノード、別のノード | 拒否 | 拒否 | 拒否 | 拒否 |
| クラスタの外のアドレス | 同じノード、別のノード | 拒否（許可に足すと通る） | 拒否 | 拒否 | 拒否 |

- 「拒否」はタイムアウトである。待ち受けの無い443は、Cで許可すると接続の拒否が返った（パケットは届いている）。
- runcのPodのほかに、gVisorのPodでもCとバックエンドの許可の併用を測り、同じ結果だった。
- 同じノードの`hostPort`は、送信のポリシーの評価より前に宛先がバックエンドのPodに書き換えられ、そのPodに対して評価されると考えられる（開発用とOCIのCiliumは、どちらも`socketLB.hostNamespaceOnly: true`である）。許可はPodの待ち受けポート（確認では8080と8443）で一致した。
- そのため、`hostPort`で公開するクラスタでは、Cだけでは足りない。Ingressのコントローラへの許可（`toEndpoints`とコンテナのポート）も要る。確認の「バックエンドの許可」は、標準の`NetworkPolicy`で書いた。
- NodePortと、ノードのアドレスを使う`LoadBalancer`は、測っていない。

**案Bの測定（同じ構成、2026-12-01）:** `wl2`のCiliumを`helm upgrade`で`policyCIDRMatchMode=nodes`にして、エージェントを再起動した。`cilium-config`の差分は`policy-cidr-match-mode`だけである。確認の後に`helm rollback`で戻し、`cilium-config`が変更前と一致することを確かめた。クライアントは、runcの2つとgVisorの1つである（B5とB6はruncだけ）。

| 許可 | ノードの80と443 | ノードの10250と6443 | クラスタの外 |
|---|---|---|---|
| B0: 全拒否 | 拒否 | 拒否 | 拒否 |
| B1: `ipBlock`の/32の80と443（今の`egressPortLimits`の形） | 許可。ただし同じノードの`hostPort`は拒否 | 拒否 | 拒否 |
| B2: `0.0.0.0/0`（`except`は`10.0.0.0/8`だけで、ノードは入れない） | 拒否 | 拒否 | 許可 |
| B3: `0.0.0.0/0`の`except`にノードを入れ、B1を併用 | B1と同じ | 拒否 | 許可 |
| B4: B3とバックエンドの許可 | 全部許可 | 拒否 | 許可 |
| B5: `except`の無い`0.0.0.0/0` | 拒否 | 拒否 | 許可 |
| B6: `172.18.0.0/24`（ポートの指定なし） | 許可。ただし同じノードの`hostPort`は拒否 | **許可** | 許可 |

- `0.0.0.0/0`の許可は、ノードに一致しなかった。調査の表を書いた時の「`except`に無い公開アドレスは全ポートが開く」という推測は、この確認では起きなかった。
- /32と/24の許可は、ノードに一致した。ノードを含む範囲をポートの指定なしで許可すると、全ポートが開く（B6）。
- 同じノードの`hostPort`は、Bでもバックエンドの許可が要る。この点はCと同じである。
- ノードに付いたプライベートアドレスでの確認である。ノードに付いた公開アドレスと、IPv6の`::/0`は確認していない。

**決定と実装（2026-12-01）:** 案Cに、TraefikのPodの9443と9080への許可を足す形にした（利用者が選択。[ADR-0081](../adr/0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)の更新）。`workload-rbac`の`tenantPublicIngress.enabled`（既定は無効）と`traefikNamespace`である。ポートはテンプレートに固定し、Traefikのchartの`apps`と`appshttp`の値と一致することを、テストで確かめる（`deploy/cluster/cilium`）。クラスタごとに`<ID>/values/workload-rbac.yaml`に書き、`join`の再実行で適用する（兼任の`default`は`platform/values/`。手順はRUNBOOK）。`join`は、この値を生成しない。

**実装の確認（Kindの`wl2`、2026-12-01）:** chartから描画したポリシーだけを`kubectl apply`した（`workload-rbac`のリリースは更新していない）。実際のTraefikのDeploymentに、確認の間だけ`hostPort`の443と80を足した。クライアントは、runcの2つ（両方のノード）とgVisorの1つで、egressを全拒否した上で測った。

- ポリシーが無いと、下の宛先は全部拒否だった。
- 適用後は、`hostPort`を持つノードの80と443、TraefikのPodの9443と9080に、3つとも届いた。ノードの80と443へのHTTPは、Traefikが301と404を返した。
- ノードの10250と6443、TraefikのPodの8000、8001、8002、9082、9100、8080、9422は、拒否のままだった。
- `enableDefaultDeny`: ほかのポリシーが選ばないPodでは、このポリシーの適用中も通信が続いた。対照として`enableDefaultDeny`を省くと、同じPodの通信が全部拒否になった。この確認の間だけ、同じラベルを選ぶ開発用の`dev-platform-nodeport-egress`を外した。
- 確認の後、ポリシーと使い捨てのNamespaceを削除し、開発用のポリシーを戻した。TraefikのDeploymentの`spec`は、変更前と一致した。
- 確かめていないもの: ノードに付いた公開アドレス、NodePort、ノードのアドレスを使う`LoadBalancer`、IPv6、`join`の再実行での適用、兼任の構成（Caddy）、Traefikから見える接続元のアドレス。
