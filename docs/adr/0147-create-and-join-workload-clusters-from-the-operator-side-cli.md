# ADR-0147: ワークロードクラスタの作成と接続は、運用者の側で実行するコマンドで行う。公式に作成する構成は1つに絞り、Platformの再起動は接続の段階に限る

**Date**: 2026-11-28
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0146](./0146-cluster-capacity-two-lines-standby-clusters-and-node-autoscaling.md)は、予備のワークロードクラスタを先に用意しておく方式をとる。予備を用意しやすいように、クラスタはコマンドを実行する程度の手間で作れるようにしたい。対象にはオンプレミスも含めるため、環境ごとにマシン、ネットワーク、LB、DNSの用意の仕方が違う。

今ある手順はOCIの検証環境向けである（`deploy/infra/oci`。2026-12-10にVultr向けに`deploy/infra/vultr`へ移した）。`cloud-init`がk3s、Cilium、gVisorを入れ、`wire/wire.sh`と関連スクリプトがクラスタ間の接続を行い、helmfileがコンポーネントを入れる。ワークロードクラスタ側のhelmfileは、bootstrapの後にもう一度適用する。3クラスタ構成での適用は1回で、確認済みの範囲は`deploy/infra/vultr/README.md`にある。ノードは各クラスタ1台である。

### 追加のときにPlatform側で変わるもの（2026-11-28、コードと設定で確認。実機では未確認）

| 対象 | 今の反映方法 |
|---|---|
| project-adminのクラスタ一覧 | ConfigMapのファイル（`PROJECT_ADMIN_CLUSTERS_FILE`）を起動時に読み、**内容が変わった時だけ**DBへ同期する（2026-12-04に実行中の読み直しを実装。それまでは環境変数を起動時に1回だけ読んだ）。読めない・解釈できないファイルは拒否し、直前の一覧を保つ。DBに入った後の`ListClusters`と配置は実行中のDBを読む |
| admin系などのクラスタへの接続（`deploy/dev/cluster/stack-values/kube-clusters.tsv`の9リリース） | `kube-clusters` Secretをディレクトリ（`PLATFORM_KUBE_CLUSTERS_DIR`、1クラスタ=`<ID>.kubeconfig`）として実行中に読み直す（2026-12-04に実装。それまでは`PLATFORM_KUBE_CLUSTERS`を起動時に1回だけ読んだ）。内容が変わったクラスタのclientとREST設定、`workloadobs-admin`のHTTP clientは捨てる。クラスタの一覧を受け取る処理は、呼ぶたびに`Registry.ClusterIDs`を読む。ディレクトリが空・読めない時は、`default`に戻さず直前の一覧を保つ。**projected tokenのaudienceはPodの定義にあるので、chartの`kubeClusters.tokenClusterIDs`に先に並べたIDだけが、rollout無しで使える**（並べていないIDのクラスタを足すと、今も値の追加とrolloutが要る） |
| iam-adminが信頼するワークロードクラスタのCA（`IAM_ADMIN_CLUSTER_CA_FILE`） | 実行中に読み直す（2026-12-04に実装。30秒ごと、内容が変わった時だけ）。解釈できないファイルは拒否し、使っているCAを保つ。ConfigMapをディレクトリでマウントしている前提（subPathだと更新されない） |
| IAMのissuerの一覧と、Hydraのtrust grant | 実行中に読み直す。再起動は不要 |
| 信頼済みシステムServiceAccount | RPCで登録する。登録に再起動は不要。クラスタ別のHydra clientの秘密はワークロードクラスタへ置き、client IDはchartの値に反映する |
| mTLSのクライアント証明書 | Platformのcert-managerに`Certificate`を作り、ワークロードクラスタへコピーする |

追加は既存のクラスタにも影響する。OCIの構成では、各ワークロードクラスタのorchestratorの`config.egressPortLimits`が全ノードの公開アドレスを持つため、ノードを追加・交換するたびに値を作り直して適用する必要がある。Platformのネットワーク許可（OCIではNSG）にも新しいノードを加える。

また、現在の構成では、Platformの各サービスが**すべてのワークロードクラスタに同じaudienceのトークン**を送る。chartはサービスごとに1つのaudienceのprojected tokenを作り、`wire.sh`は全ワークロードクラスタに同じissuerとaudienceを信頼させる。あるクラスタのapiserverが侵害されると、受け取ったトークンを有効期限（既定3,600秒）の間、他のクラスタに使える可能性がある（起草の時点では設定からの推定。2026-11-29に再現した。下の「更新（2026-11-29）: audienceの使い回しの再現」）。ADR-0097の2026-11-20の更新が扱う「資格情報の影響範囲」は、ワークロードクラスタからPlatformへの向きであり、この向きは含まない。

詳細な設計は[cluster-autoscaling-design.md](../design/cluster-autoscaling-design.md)、実装の進み具合は[cluster-autoscaling-implementation-todo.md](../todo/cluster-autoscaling-implementation-todo.md)にある。

## Decision

### 1. クラスタを作る操作は、稼働中のPlatformでは行わない

作成と接続は、運用者の端末またはCIで実行する公式のコマンドで行う。SSH鍵と管理者のkubeconfigは実行する側に置き、Platformには保存しない。Platformが受け持つのは、登録、状態の管理、容量の判定と通知（ADR-0146）である。

### 2. 入口は2つにし、接続の段階から合流する

コマンド名は仮で、`minerva-operator clusters`の下に置く。

| 段階 | 内容 |
|---|---|
| `preflight` | 何も変更せず、前提条件を検査する |
| `create` | SSHで接続できるLinuxマシンに、公式構成のKubernetesを作る。既存のクラスタを使う場合は飛ばす |
| `join` | コンポーネントの導入、Platformとの接続、`STANDBY`としての登録 |
| `verify` | 受け入れ検査。合格を登録情報に記録する |
| `activate` | `ACTIVE`にする（ADR-0146の自動の切り替えと同じ操作） |

- クラスタごとの設定は1つのファイルにまとめる（ID、アーキテクチャ、ドメイン、ノードの接続先など）。秘密は直接書かず、参照にする。
- どの段階も何度実行してもよいようにし、失敗した場合は再実行で続きから進める。
- コンポーネントの導入は既存のhelmfile（`deploy/helmfile/workload-cluster.yaml.gotmpl`）を使い、コマンドは順序の制御と検査を受け持つ。
- `join`を`create`より先に実装する。`join`はクラウド、オンプレ、独自に作ったクラスタのどれでも使える。
- `join`は、新しいクラスタだけでなく、Platformと既存のクラスタに必要な変更も扱う。ネットワークの許可は環境ごとに違うので、`join`の中の1つの工程として分け、環境ごとの手順（自動または手作業）を差し込めるようにする。

### 3. 公式に作成する構成は1つにする

- `create`が対応するのは、k3s、Cilium、gVisorを使う構成だけにする。OSとバージョンは固定する。
- 既存のクラスタは、`preflight`と`verify`に合格すれば接続できる。その作成と更新は利用者の責任とする。
- マシンの調達、外部のLB、DNS、ストレージは前提条件にし、何が必要かを文書にする。
- 今のOCI構成は単一ノードの検証用である。本番向けのコントロールプレーンの冗長化、etcdのバックアップ、ストレージ、作成後のバージョン更新とノードの交換は、本ADRでは決めない。`create`を本番向けとして提供する前に決める。

### 4. Platformの再起動は接続の段階に限り、有効化では行わない

- 当面、`join`はPlatformの設定の再適用とrolloutを伴ってよい。クラスタを`ACTIVE`にする前に済ませる。
- `activate`は状態の変更だけにする。再起動や設定の再適用を要しない。これで、再起動が自動の切り替え（ADR-0146）の経路に入らない。
- **不変条件: Platformのすべての対象サービスがそのクラスタを認識するまで、`ACTIVE`にしない。** クラスタを横断する処理（Projectの削除、GC、孤児の報告など）は、各サービスが起動時に持つクラスタの一覧しか回らない。Project Serviceでは`ACTIVE`なのに、あるサービスの一覧に無いクラスタがあると、そのクラスタへのリクエストは`ErrUnknownCluster`で失敗し、横断する処理はそのクラスタを飛ばして、削除されるべきCRDが残る。
- このため`verify`は、運用者の端末からの疎通だけでなく、**Platform側の各サービスがそのクラスタを認識して到達できること**を確認する。確認の方法は実装時に決める。
- 受け入れ検査には、少なくともgVisor、Cilium（NetworkPolicy）、ストレージ、LB、DNSと証明書、そのクラスタの監視とアラートの送信先、Platformとの双方向の疎通、Workload Identityの交換を含める。

再起動を無くす作業は、後の改善にし、本ADRの前提条件にはしない。**2026-12-04に実装した（設計書6.9）。** 当初の文面の「クラスタの一覧を`ListClusters`から取る」は採らず、`kube-clusters` Secretのディレクトリを読み直す形にした（Secretを書ける主体が今と同じで、9サービスのトークンの宛先をProjectのDBを書ける主体に渡さずに済むため。2026-12-04に利用者が選択）。`join`が付ける接続の要約値の注釈（rollout）の廃止と、認識の確認の読み込み完了の待ち合わせは未実装である。

### 5. admin系のトークンのaudienceは、クラスタごとに分ける

Platformの各サービスがワークロードクラスタへ送るトークンは、クラスタごとに別のaudienceにし、各クラスタは自分のaudienceだけを信頼する。あるクラスタが受け取ったトークンを、他のクラスタで使えないようにする。実装の前に、現在の構成でトークンを別のクラスタに使えることを再現して確認する。トークンの用意の方法（projected tokenをクラスタの数だけ持つか、TokenRequest APIで取得するか）は実装時に決める。前者はクラスタを追加するときにrolloutが要るが、4の範囲に収まる。

### 6. 公開する環境では、PSLの登録を`ACTIVE`の前提条件にする（2026-12-01に置き換えた。下の更新）

[ADR-0080](./0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)の6のとおり、公開前に`<cluster>.apps.<domain>`をPublic Suffix Listに登録する（またはクラスタごとに別の登録ドメインを使う）。外部の審査を待つので、予備の用意の中で済ませる。クラスタ名をまとめて登録できるか、ワイルドカードのルールがADR-0080の分離の要件を満たすかは未確認で、ここでは決めない。外部に公開しない環境での扱いも未決である。

**2026-12-01の更新:** 調査の結果は[設計書8.1](../design/cluster-autoscaling-design.md)にある。「クラスタごとに別の登録ドメインを使う」は、同じクラスタの中を分離しないので、代替にならない。ワイルドカードのルール`*.apps.<domain>`は、クラスタ名ごとの登録を不要にする（Chromiumで確認。FirefoxとSafariは未確認）。小規模な利用の申請は断られる見込みである。**同日の決定（利用者が選択）: この節の前提条件を置き換える。** PSLの登録は`ACTIVE`の一律の条件にしない。登録が無ければ、公開の有無によらず、アプリをデプロイできる全員が互いに信頼できる利用に限る（条件は[ADR-0080](./0080-tenant-default-hostname-and-wildcard-tls-on-dedicated-entrypoint.md)の6の同日の決定）。互いに信頼できないテナントを受け入れる場合は、登録が要る。

## Alternatives Considered

### Alternative 1: Platformのサービスがクラスタを作る
- **Pros**: Consoleから操作でき、完全に自動にできる。
- **Cons**: テナントの要求も受けるPlatformが、SSH鍵やクラウドの強い資格情報を持つ。環境ごとの作成処理をPlatformに実装する必要がある。
- **Why not**: 侵害されたときの影響が大きく、オンプレの多様さに対応しきれない。

### Alternative 2: minervaは作成を扱わず、登録と受け入れ検査だけを提供する
- **Pros**: 保守する範囲が最も小さい。
- **Cons**: 利用者が構成を一から作る必要があり、構成のばらつきで受け入れ検査の失敗が増える。
- **Why not**: コマンドで簡単に作れるようにする要件を満たさない。`join`を先に実装するので、当面はこの状態になる。

### Alternative 3: `create`の実装にCluster APIを使う
- **Pros**: 作成、更新、ノードの増減を宣言的に扱える。対応する基盤が増やせる。
- **Cons**: 管理用のクラスタとプロバイダの運用が増える。対象のオンプレ環境で使えるプロバイダは未確認。
- **Why not**: 当初の公式構成が1つなら、SSHでの作成で足りる。ADR-0097がCluster APIを見送ったのは配置先の決定に合わないためなので、作成の手段としては、対応する基盤を増やすときに改めて比較する。

### Alternative 4: 基盤ごとのプラグインを用意して、多くの環境で作成に対応する
- **Pros**: 利用者がどの環境でも`create`を使える。
- **Cons**: 基盤の数だけ実装、検証、保守が必要になる。
- **Why not**: 検証できる環境が限られる。要件が出てから足す。

### Alternative 5: 先に、再起動なしでクラスタを追加できるようにする
- **Pros**: `join`がPlatformのrolloutを伴わず、失敗の影響が小さい。
- **Cons**: 9リリースの接続、起動時に取る一覧、iam-adminのCA、project-adminの同期をすべて直すまで、コマンドが提供できない。
- **Why not**: 有効化の前の再起動なら、容量の追加を妨げない。

## Consequences

### Positive
- クラウドでもオンプレでも、同じ接続と検査の手順になる。
- クラスタを作る強い権限をPlatformが持たない。
- 受け入れ検査で見つかる失敗は、テナントを配置する前に分かる。

### Negative
- 公式構成の保守（OS、k3s、Cilium、gVisorの組み合わせの検証）が必要になる。
- 当面、`join`はPlatformのrolloutを伴い、実行する側にPlatformの管理者のkubeconfigも要る。rolloutの失敗は、稼働中のPlatformに影響しうる。
- 作成そのものの自動化は、実行する環境（運用者またはCI）の整備に依存する。

### Risks
- 作成より、作成後の更新、証明書の更新、ノードの交換の方が手間になる可能性がある。公式構成でどこまで支援するかは、`create`を本番向けにする前に決める。
- クライアント証明書のコピーは、更新を自動で追わない（有効期間1年）。`join`は初回の配布だけを扱い、更新は[ADR-0134](./0134-issue-workload-cluster-client-certificates-through-kubernetes-csr-pulled-by-the-platform.md)（proposed）で扱う。
- 今のbootstrap（`deploy/dev/cluster/bootstrap.sh`）はインストール全体を対象にする。1クラスタ分だけを安全に実行できるように分けられるかは未確認。
- 5のaudienceの分離が済むまでは、Contextに書いた影響範囲が残る。

## 実装時の変更点

1. `wire.sh`と`wire/prereqs.sh`の手順を、共通の処理とOCI固有の処理に分けて洗い出す。bootstrapをクラスタ単位に分けられるか確認する。
2. admin系のトークンをクラスタ間で使い回せることを再現し、audienceをクラスタごとに分ける（`mc_auth_config`、各chartの`kubeClusters`、`oidc-trust.sh`）。クラスタの追加とは独立に進められる。
3. `preflight`、`join`、`verify`を実装する。ADR-0146の`STANDBY`と、状態を変えるRPCが前提になる。
4. `activate`と、不変条件（4）の確認を実装する。ADR-0146の自動の切り替えは、これより後に有効にする。
5. `create`を実装する。
6. （後の改善）クラスタの追加でPlatformの再起動を要らなくする。

## 更新（2026-11-29）: 値の正と、認識の確認方法

接続手順の調査（[設計書6.5](../design/cluster-autoscaling-design.md)）を受けて、次の2つを決めた。どちらも実装はこれからである。

### Platformと各クラスタのHelmの値の正は、共有の値ディレクトリにする

運用者がgitなどで共有する、helmfileの値ディレクトリ（全クラスタ分）を正とする。`join`はそのディレクトリを入力にし、追加するクラスタの値と、一覧に依存する値（admin系の接続情報、project-adminのクラスタ一覧など）を書き込んでから適用する。

- **適用する前に、登録されている全クラスタが値と接続情報に含まれることを確かめる。** 1つでも欠ければ、何も変更せずに失敗する。古いディレクトリから実行して、`ACTIVE`のクラスタがadmin系の接続情報から消えること（4の不変条件の違反）を防ぐ。
- ディレクトリの共有と、同時に実行しないことは、運用者の責任とする。秘密はディレクトリに置かない（2のとおり参照にする）。
- 見送った案: 稼働中のリリースの値に足して`helm upgrade`する（利用者の値ファイルと食い違い、次の`helmfile sync`で追加分が消える）。PlatformのDBに接続情報を持たせて値を生成する（スキーマとRPCが増え、DBを書き換えられる権限の影響が大きくなる）。

### 各サービスがクラスタを認識したことは、指標で確認する

`pkg/kubeclient.Registry`が、クラスタごとの到達の可否を指標にする。`verify`はPlatformのPrometheusに問い合わせ、対象のサービスの全レプリカが、対象のクラスタに到達できると報告していることを確認する。1つでも欠ければ不合格にする。

- 理由: 実装が1か所で済み、全レプリカを漏らさない。接続が切れたときのアラートにも使える。
- 影響: `verify`を実行する側に、PlatformのPrometheusへの経路が要る。反映は収集の間隔だけ遅れる。
- 見送った案: 各サービスに内部RPCを足す（Serviceを通すと1つのレプリカにしか届かない）。各Podに直接接続する（Podを列挙して接続する権限が要る）。
- project-adminは`ListClusters`で、iam-adminはWorkload Identityの交換で確認する。

## 更新（2026-11-29）: 設定ファイル、ネットワークの許可、自動化の資格情報

### 設定ファイルは、クラスタごとに1つにする

[設計書6.2](../design/cluster-autoscaling-design.md)の形式にする。2の「秘密は参照にする」の形は、`file:<path>`か`env:<名前>`にする（[ADR-0120](./0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)と同じ`pkg/secretref`の形式）。上の更新の値ディレクトリは、このファイルの`valuesDir`で指定する。読み込みと検証は`cli-operator/internal/clusterconfig`に実装した。

### ネットワークの許可は、手作業とフックから選べるようにする

設定の`networkAdmission.mode`で選ぶ。`manual`は必要な許可を表示して、通るまで待つ。`hook`は利用者の実行ファイルを実行する。どちらの場合も、通ったことは`join`と`verify`が疎通で確かめる。

- 理由: 許可の仕組みは環境ごとに違う。OCIのように自動化できる環境は`hook`で自動化し、それ以外は`manual`で進められる。
- 見送った案: `manual`だけにする（自動化できる環境でも、実行が毎回止まる）。
- フックに渡す引数と終了の扱いは、`join`の実装時に決める。

### CIと外部の自動化は、専用の信頼済みシステムサービスを使う

自動化専用の信頼済みシステムサービスを登録し、`pkg/caller`で必要なRPCだけを許可する。人のOperatorの資格情報はCIに置かない。まだ実装していない。

- 理由: 人のOperatorのトークンをCIに置くと、CIから漏れた場合の影響がOperatorの全権限になる。
- 実装（2026-11-29）: サービスグループ`cluster-automation`の信頼済みシステムサービスである（[設計書4.4](../design/cluster-autoscaling-design.md)）。`platform-automation`とは別のグループにする。
- 接続の工程に含まれる信頼済みシステムサービスとHydra clientの登録（設計書6.3の7）を自動化のサービスに許すかは、下の更新「トークンの用意の方法と、信頼済みSAの登録」で決めた。

## 更新（2026-11-29）: audienceの使い回しの再現

5の前提を、Kindの2つのワークロードクラスタで再現した。分離はまだ実装していない。

- 方法: `wl2`と、同じ信頼設定（`deploy/dev/cluster/oidc-trust.sh`）だけを持つ使い捨ての単一ノードクラスタ`wl3`を使った。トークンは、稼働中の`application-admin`のprojected tokenと同じServiceAccountとaudience（`minerva-workload-api`）で、PlatformのTokenRequest APIから発行した。apiserverから取り出したものではない。クライアント証明書を含まない設定で、このトークンだけで認証した。
- 結果: **同じトークンが、`wl2`と`wl3`の両方で`platform:system:serviceaccount:application:application-admin`として認証された。** Platformのapiserverは拒否した。別のaudienceのトークンは、3つとも拒否した。
- 影響: このユーザーには、ワークロードクラスタの`workload-rbac`が同じ名前で権限を与える。`wl2`では、`environments`と`applications`の作成と削除、Secretの作成などを、クラスタ全体で行える（ClusterRoleBinding）。接続されたクラスタはどれも同じ形になるので、あるクラスタで受け取ったトークンは、他のクラスタでこの権限を使える。`wl3`には`workload-rbac`を入れていないので、確かめたのは認証までである。
- 範囲: 試したのは`application-admin`のトークンだけである。他のadmin系も同じ仕組みでトークンを送るので、同じと考える。
- 5の決定は変えない。

## 更新（2026-11-29）: トークンの用意の方法と、信頼済みSAの登録

### admin系のトークンは、クラスタごとのprojected tokenにする

5で実装時に決めるとした方法は、projected tokenにする。chartがクラスタの数だけトークンを作り、audienceは`<接頭辞>-<クラスタID>`をchartが組み立てる。各クラスタは自分のaudienceだけを信頼する。実装した（[設計書6.6](../design/cluster-autoscaling-design.md)）。

- 理由: kubeletが更新するので、追加のRBACも、サービスのコードの変更も要らない。クラスタの追加には接続情報の追加で元々rolloutが要り、4の範囲に収まる。
- 影響: トークンの数はクラスタの数だけ増える。audienceの分離より前の構成からの移行は、apiserverの信頼とPlatformの値の両方を変える必要があり、間は到達できない（未リリースなので互換の扱いは作らない）。
- 見送った案: TokenRequest APIで取得する（自分のServiceAccountのトークンを発行するRBACと、9リリース分の取得と更新のコードが要る）。

### 信頼済みシステムサービスの登録は、人のOperatorが実行する

接続の工程のうち、信頼済みシステムサービスとHydra clientの登録は、自動化のサービスに許さない。自動化に許すのは、クラスタの一覧、状態の変更、検査の記録である。

- 理由: 登録は権限を与える操作で、許すと自動化のサービスは自分より強い権限を作れる。CIの資格情報が漏れた場合の影響が、Operatorに近くなる。
- 影響: CIから実行した`join`は、この工程で止まる。人のOperatorが登録してから再実行する。
- 見送った案: 自動化にも許す（CIだけで`join`が完了する）。

## 更新（2026-11-29）: コマンド名と、フックの渡し方

### コマンドは`minerva-operator clusters`にまとめる

2の仮の名前を確定する。`preflight`、`create`、`join`、`verify`、`activate`は`minerva-operator clusters`の下に置き、`minerva-operator projects clusters`にあった`list`、`set-state`、`set-limits`、`record-verification`もそこへ移した（移動は実装済み。古い名前は残さない）。

- 理由: クラスタの操作が1か所になる。クラスタはProjectより下の概念ではない。
- 見送った案: 作成と接続のコマンドだけを`clusters`に置く（似た名前が2か所にできる）。`projects clusters`の下に足す（名前と中身がずれる）。

### フックには、必要な許可を標準入力のJSONで渡す

`networkAdmission.mode: hook`の実行ファイルは、引数なしで実行し、必要な許可の一覧（送信元、宛先、ポート）をJSONで標準入力に渡す。終了コード0は成功で、それ以外は`join`を失敗させる（再実行すると続きから進む）。実行の上限は10分である。JSONの項目名は`join`の実装時に確定する。まだ実装していない。

- 理由: 複数のノードと複数の許可を、区切り文字の約束なしで渡せる。項目を後から足せる。必要な許可の定義が`join`の側にまとまる。
- 影響: `join`の再実行でフックも再び実行されうるので、フックは何度実行してもよいように作る必要がある。終了コード0でも、通ったかどうかは`join`と`verify`が疎通で確かめる（上の更新）。
- 見送った案: 環境変数で渡す（複数の値に区切り文字の約束が要る）。引数で設定ファイルのパスとクラスタIDだけを渡す（必要な許可の定義がフックの側に分かれる）。

## 更新（2026-11-29）: クラスタ固有の値、`join`の実装、通しの検査、フックのJSON

`join`の実装の前に、次の4つを決めた。どれもまだ実装していない。

### クラスタ固有のHelmの値は、`join`が生成する

新しいクラスタ固有の値（今はOCI向けの`deploy/infra/vultr/wire/lib.sh`の`mc_workload_values`が生成するもの）は、`join`が設定ファイルから生成して、値ディレクトリに書く。利用者の上書きは、別の層に置く。設定ファイルには、Platformのドメインの項目を足す。項目名と、値ディレクトリの中の配置は、実装時に確定する。

- 理由: クラスタを追加するたびの手作業が要らない。
- 影響: ワークロード向けのPlatformの入口の名前の付け方（`workload.`、`hydra.`、`s3.`、`iam-authz.`、`otlp.<Platformのドメイン>`の8002番）が、`join`の前提になる。
- 見送った案: 利用者が用意し、`join`は一覧に依存する値だけを書く（どんな構成にも合うが、追加のたびの手作業が多い）。

### `join`の工程は、Goで実装する

前提の導入、証明書の配布、Secret、信頼済みシステムサービスの登録などは、CLIの中でGoで実装する。helmfileは外部のコマンドとして呼ぶ。

- 理由: 工程ごとに、再実行と失敗をテストできる。シェルとtofuの出力に依存しないので、どの環境でも使える。
- 影響: `wire.sh`は当面そのまま残るので、同じ処理が2か所になる。
- 見送った案: `wire.sh`を一般化して、CLIから順に呼ぶ（再実行や失敗の扱いをテストしにくく、CLIの配布にリポジトリが要る）。

### 通しの検査は、`verify`がCRDを直接作る

`verify`は、新しいクラスタに検査用のEnvironmentとApplicationのCRDを直接作り、Readyになることを確かめて、削除する。

- 理由: Platformの配置の仕組みに、例外を足さなくてよい。
- 影響: 公開APIからの作成の経路（admin系の書き込み）は、この検査では通らない。admin系が新しいクラスタに到達できることは、指標の検査で確かめる。
- 見送った案: `STANDBY`のクラスタを指定してProjectを作れるRPCや権限を足す。

### フックに渡すJSON

```json
{"clusterId":"w3","rules":[{"from":"cluster:w3","to":"platform","host":"api.example.com","port":6443,"protocol":"tcp"}]}
```

`from`と`to`は論理名で、`platform`、`storage`、`nats`か`cluster:<ID>`である（`storage`と`nats`は専用クラスタがある構成だけ。2026-12-12、[分離構成の設計](../design/cluster-join-dedicated-data-clusters-design.md)）。接続先は、ホスト名とポートで渡す。IPアドレスへの変換は、フックが行う。

- 理由: NATや出口の固定アドレスがある環境では、`join`は正しい送信元アドレスを知れない。
- 見送った案: ノードのIPアドレスも渡す。

## 更新（2026-11-29）: 値の層と、既存のクラスタの公開

クラスタ固有の値の生成を実装するときに、次の2つを決めた（[設計書6.3](../design/cluster-autoscaling-design.md)）。

### 値の層を5つにする

`join`が生成する層（`<valuesDir>/<ID>/generated/`）を、全クラスタ共通の層の上に足す。利用者の上書き（`<valuesDir>/<ID>/values/`）は、その上に置く。helmfileの生成器を直した。クラスタIDは、`base`、`shared`、`platform`を指定できない。

- 理由: 「利用者の上書きは別の層に置く」には、クラスタごとの上書きの層が要る。`join`が生成の層を丸ごと作り直せるので、古い生成値が残らず、利用者の値も消えない。
- 見送った案: 4層のまま、上書きは全クラスタ共通の層にする（クラスタごとの上書きができず、生成値は上書きできない）。4層のまま、キー単位で併合する（どのキーが生成値か区別できず、古い生成値が残りうる）。

### 既存のクラスタでは、公開の方法を生成しない

`hostPort`と`ClusterIP`は、servicelbを無効にしたk3sの場合だけ生成する。`existing`では公開の方法を利用者に任せ、chartの既定のままにする。ただし、`web`（平文のHTTP）、`workload`、`tenantnats`はServiceから外す。chartの既定の`LoadBalancer`は、この3つも公開するからである。

- 見送った案: 常に`hostPort`にする（LBを使うクラスタでは利用者が打ち消す必要がある）。設定ファイルで公開の方法を選ぶ（項目とテストの組み合わせが増える）。chartの既定のままにして文書に書く（上書きを忘れると、平文の入口が外から到達できる）。

## 更新（2026-11-29）: 接続情報と、ノードの公開アドレス

「適用する前に、登録されている全クラスタが値と接続情報に含まれることを確かめる」を実装するときに、次の2つを決めた（[設計書6.3](../design/cluster-autoscaling-design.md)）。

### 各クラスタの接続情報は、値ディレクトリに置く

`join`が`<valuesDir>/<ID>/connection.yaml`に、API serverのURL、CAの証明書、公開アドレスを書く。秘密は入れない。適用前の確認は、同梱の`default`を除く登録済みの全クラスタにこのファイルがあり、URLが登録と一致することである。

- 理由: Platformの接続情報は毎回全クラスタの分を作るので、既存のクラスタのCAが要るが、登録情報には無い。値ディレクトリを正とする決定に沿う。
- 見送った案: 稼働中のSecretに足す（値ディレクトリを正とする決定を変えることになる）。毎回、各クラスタのapiserverから取る（`join`を実行する端末に、全クラスタへの管理者の権限が要る）。

### ノードの公開アドレスは、利用者が設定ファイルに書く

`publicAddresses`と`platform.publicAddresses`を必須にし、公開アドレスが無い場合は`none`と書く。`egressPortLimits`は、接続情報にある全クラスタとPlatformのアドレスから作る。

- 理由: NATや、NodeにExternalIPが無い環境では、自動では正しく分からない。漏れたアドレスは制限されず、漏れにも気づけない。書き忘れは、読み込みで止まる。
- 影響: アドレスを変えたら、利用者が設定を直して適用し直す必要がある。書いた一覧が正しいかは確かめない。
- 見送った案: Nodeから自動で取る（漏れても気づけない）。利用者の値の上書きに任せる（書き忘れると、制限が掛からない）。

## 更新（2026-11-29）: 既存クラスタの再生成、Platformのファイル、共通の層

`join`の工程5、6、9の前に決めるとしていた4つを決めた（[設計書6.3](../design/cluster-autoscaling-design.md)）。接続情報の項目と判定は実装した。工程そのものは、まだ実装していない。

### 生成の層を作り直すのに要る項目は、接続情報に置く

`<valuesDir>/<ID>/connection.yaml`に、`tenantDomain`と`distribution`を足す。ノードの公開アドレスが増えると、全クラスタの`egressPortLimits`が変わる。値ディレクトリだけで、既存の全クラスタの生成の層を作り直せるようにする。

- 見送った案: 既存のクラスタは`egressPortLimits`のキーだけを書き換える（他の生成値が更新されず、生成の層が無いクラスタを扱えない）。各クラスタの設定ファイルも値ディレクトリで共有する（手元のパスと秘密の参照が、別の端末で解決できない）。

### `platform.publicAddresses`が食い違えば、失敗させる

`<valuesDir>/platform/connection.yaml`があれば、それを正とする。設定ファイルの`platform.publicAddresses`が違えば、何も書かずに失敗し、両方の値を示す。アドレスの順序と表記の違いは、食い違いにしない。Platformを変える場合は、利用者がこのファイルを直してから再実行する。

- 理由: 古い設定ファイルの値に従うと、そのファイルに無いアドレスの制限が外れる。
- `platform.domain`も同じファイルに置き、同じ扱いにする。既存のクラスタの値を作り直すのにPlatformのドメインが要り、1つの設定ファイルの誤りで全クラスタの値が書き換わるのを防ぐためである。
- 見送った案: 実行した設定ファイルの値で書き換える（上の理由）。設定ファイルの項目を無くす（最初のファイルを書くための手順が別に要る）。

### `default`がワークロードを動かすかは、Platformのファイルに書く

`<valuesDir>/platform/connection.yaml`に、必須の`defaultRunsWorkloads`を足す。`true`なら、`join`はPlatformの接続一覧に`default`を残す（残し方の実装は工程6）。省略は拒否し、`false`とみなさない。

- 見送った案: 登録の状態から推測する（`DRAINING`で予約が無いだけのクラスタを、使わないと誤る）。当面は`default`を使わないPlatformだけを扱う（Kindの構成で工程6を通しで確認できない）。

### `base/`と`shared/`は、利用者が用意する

`join`は作らない。どちらかが無ければ、何も変更せずに失敗するようにする（判定は`join`で実装する）。

- 理由: イメージの場所や証明書の発行者などは、環境ごとに違う。
- 見送った案: `mc_render_shared`をGoに移して`join`が作る（開発用の値への依存と、設定の項目が増える）。

### 接続情報だけを書くコマンド

`minerva-operator clusters record-connection -f <設定ファイル>`を足した。登録済みのクラスタの`connection.yaml`と、無ければ`platform/connection.yaml`を書く。何も適用しない。`join`を使わずに登録したクラスタと、apiserverのCAの交換に使う。

## 更新（2026-11-29）: 前提の入力と、Platformの接続の反映

`join`の工程1と6の前に、次の2つを決めた。

### ACMEのアカウントと、アラートの通知先は、設定ファイルに書く

`acme.email`（必須）、`acme.server`（省略するとLet's Encryptの本番）、`secrets.alertmanagerWebhook`（`file:`か`env:`の参照）を足す。`join`は、DNS-01の発行者、証明書、通知先のSecretを作る。DNS-01のプロバイダは、今の手順と同じくCloudflareだけにする。

- 理由: クラスタを追加するたびの手作業が要らない。
- 影響: Cloudflare以外のDNSを使う環境は、今は`join`を使えない。
- 見送った案: 発行者、証明書、通知先のSecretを利用者が事前に用意し、`join`は確認だけする（DNSプロバイダを選ばないが、追加のたびの手作業が増える）。

### Platformの接続は、値をファイルに書き、SecretとConfigMapは`join`が直接適用する

project-adminのクラスタ一覧とadmin系の`kubeClusters`は、`<valuesDir>/platform/generated/`に書いてhelmfileで適用する。kubeconfigのSecretと、iam-adminが使うCAのConfigMapは、各クラスタの`connection.yaml`から`join`がAPIで適用する。Platformの層の配置は、クラスタと同じ`platform/{generated,values,bootstrap}`にする。Platformの接続の反映は、まだ実装していない。ACMEと通知先を使う工程1は実装した。

- 理由: chartを変えなくてよく、`wire.sh`で確かめた形のままになる。SecretとConfigMapの中身は、CAとトークンのパスだけで、値ディレクトリから毎回作り直せる。
- 影響: helmfileだけでは、このSecretとConfigMapは作られない。CAだけを変えた場合は、Podの定義が変わらないので、`join`がrolloutする必要がある。
- 見送った案: chartがURLとCAからSecretとConfigMapを生成する（helmfileだけで再現できるが、10個のchartの変更と、Kindの長期トークンの経路の変更が要る）。

### 手作業のネットワークの許可は、確認を求める

`join`の工程3を実装するときに、上の更新の「`manual`は必要な許可を表示して、通るまで待つ」を次の形にした。許可の一覧を表示して、端末なら確認を求める。端末でなければ、`--network-admitted`を付けて再実行する。

- 理由: この工程の時点では、接続先の中から通信するものが無いので、`join`は通ったかどうかを確かめられない。通ったことを後の工程と`verify`が疎通で確かめるという決定は変えない。

## 更新（2026-11-29）: 接続先のURLと、Platformに適用する範囲

`join`の工程6の前に、次の2つを決めた。工程6を実装した（[設計書6.3](../design/cluster-autoscaling-design.md)）。

### Platformから接続先に接続するURLは、設定ファイルに必ず書く

設定ファイルに必須の`apiServerURL`を足す。登録の`api_server_url`と`connection.yaml`に書き、JWKSのURLは`<apiServerURL>/openid/v1/jwks`にする。登録済みのクラスタでは、登録の値と一致することを求める。

- 理由: Platformから接続するURLは、実行する端末が使うURLと違いうる（NAT、別名、トンネル）。どの環境でも書ける。
- 影響: apiserverの証明書がこのホストを含むことと、JWKSを匿名で読めることが、接続先の前提になる。JWKSは`preflight`で確かめる。iam-adminが別の経路でJWKSを取得する構成（KindのJWKSのプロキシ）は、`join`では扱えない。
- 見送った案: 省略するとkubeconfigのURLを使う（トンネルや別名のkubeconfigで、誤ったURLが登録される）。`https://api-<ID>.<platform.domain>:6443`の命名から作る（この名前でない既存のクラスタを接続できない）。

### `join`は、接続を持つリリースだけをPlatformに適用する

`platform-cluster.yaml.gotmpl`のうち、project-admin、iam-admin、`kubeClusters`を持つ9リリースだけを、selectorで適用する。

- 理由: 全体を適用すると、値ディレクトリと稼働中の状態が違う場合に、接続と関係の無いサービスも変わる。
- 影響: この11リリースの値（bootstrapが書いたclient IDを含む）が値ディレクトリにそろっていることと、`--repo`のチェックアウトが導入済みの版であることは、利用者の前提のままである。稼働中の接続を削除する、または変える適用は、`join`が適用の前に拒否する。
- 見送った案: Platform全体を適用する（上の理由）。適用せずに、利用者にコマンドを実行させる（クラスタを追加するたびの手作業が増える）。

## 更新（2026-11-29）: 既存のクラスタに適用するための資格情報

### 接続済みの各クラスタの設定ファイルを、`join`に渡す

工程9では、接続済みのワークロードクラスタの設定ファイル（クラスタごとに1つ。`kubeconfigFile`を持つ）も`join`に渡し、`join`が各クラスタのorchestratorのリリースを適用する。未実装である。`default`の扱い（Platformがワークロードを兼任する構成）は、この決定に含まない。

- 理由: 適用までを`join`が行うので、適用の漏れを`join`が検出できる。設定ファイルの形式は増えない。
- 影響: `join`を実行する端末に、接続済みの全クラスタの管理者のkubeconfigが要る。
- 見送った案: 値だけを作り直して適用は手作業にする（適用の漏れを検出できない）、クラスタごとに実行する別のコマンドに分ける（実行の漏れを防ぐ仕組みが別に要る）。

2026-11-30の追記: この決定の設定ファイルは、同じ形式のまま、工程9が使う項目だけを読んで検証する（[設計書6.3](../design/cluster-autoscaling-design.md)）。ノードを足すたびに`join`の再実行が要り、使わないACMEの連絡先と秘密の参照まで、実行する端末にそろえる必要があったためである。

## 更新（2026-11-29）: 兼任の構成と、工程9の適用の条件

### Platformがワークロードを兼任する構成にも、クラスタを追加できるようにする

`defaultRunsWorkloads: true`では、`join`は`default`のorchestratorにも`egressPortLimits`を適用する。生成するのは`platform/generated/orchestrator.yaml`の`config.egressPortLimits`だけで、1クラスタ兼用の`helmfile.yaml.gotmpl`で適用する。あわせて、IAMの`cluster-ca`に、PlatformのPodが自分のapiserverを信頼するCA（`kube-root-ca.crt`）を含める。`cluster-ca`はワークロードクラスタのCAだけで作り直していて、IAMがほかに信頼するのはシステムのルート証明書だけなので、`default`の公開鍵をapiserverから読む構成では、読めなくなる（コードの確認で、再現はしていない）。

- 理由: 1クラスタで始めて、後からクラスタを足せる。`default`のテナントから追加するクラスタのノードへの通信は、そのクラスタから見れば外からの通信で、Ciliumの`ipBlock`で制限できる見込みである（2026-11-29のKindの確認は、単純な許可だけである。orchestratorが作るポリシーでの通信は確かめていない）。
- 影響: 兼任の`default`のorchestratorの導入に、`helmfile.yaml.gotmpl`と値ディレクトリの層を使うことが前提になる。
- 見送った案: 兼任の構成には追加できないようにする（実装は小さいが、追加の予定がある環境は、最初から分けて導入する必要がある）。

### 工程9は、通信の制限だけが変わる場合に適用する

工程9は、orchestratorを適用する前に、`helmfile template`の結果と稼働中のDeploymentを比べ、`PLATFORM_EGRESS_PORT_LIMITS`のほかに違いがあれば拒否する。稼働中の制限が外れる適用も拒否する。確認は、`join`が何かを変える前に行う（[設計書6.3](../design/cluster-autoscaling-design.md)）。

- 理由: 値ディレクトリが実態より古いクラスタ（手作業で接続したもの）に適用すると、client IDが失われ、デプロイの通知と監査の送信が止まる。
- 影響: chartや値の更新を、`join`に乗せて配ることはできない。ノードのアドレスが無くなった場合は、利用者が先に手で適用する。
- 見送った案: 確認せずに適用する（上の理由）。orchestratorのDeploymentの環境変数だけを直接書き換える（Helmのリリースと実態がずれ、次の適用で戻る）。

## 更新（2026-11-29）: `verify`の検査用リソースと、身元の確認の接続先

### 検査用のリソースは専用のNamespaceに作り、残った分は次の実行で削除する

`verify`がリソースを作る検査（隔離、通しなど）は、実行ごとに目印のラベルを付けた専用のNamespaceに作り、終了時に削除する。中断で残った分は、次の実行の最初に削除する。通しの検査のEnvironmentが作るNamespaceも同じ扱いにする。同じクラスタへの`verify`の同時実行は対応しない。未実装である。

- 理由: 中断のたびに手作業の片付けが要らない。
- 影響: `verify`は、目印のあるNamespaceを削除する権限と処理を持つ。
- 見送った案: 残りがあれば不合格にして手順を表示する（自分が作っていないものを消すことは無いが、中断のたびに手作業が要る）、リソースを作る検査を後回しにする。

### 他のクラスタには、`connection.yaml`のURLとCAで接続する

「このクラスタ向けのadmin系のトークンが、他のクラスタで拒否される」の確認は、値ディレクトリの各クラスタの`connection.yaml`のURLとCAを使い、10分の短命トークンだけを資格情報として送る。他のクラスタのkubeconfigは使わない。

- 理由: 渡すファイルと、必要な権限が増えない。
- 影響: `verify`を実行する端末から、全クラスタのapiserverに到達できる必要がある。
- 見送った案: 接続済みの各クラスタの設定ファイルを渡す（`join`の`--connected-config`と同じ形）。

実装では、送るトークンを、admin系のSAではなくPlatformの`default/default`のものにした。受け取ったクラスタが、新しいクラスタで使える権限を持たないようにするためである。確かめられる範囲は、[設計書6.4](../design/cluster-autoscaling-design.md)に書いた。

## 更新（2026-11-29）: 検査用のイメージ

### `verify`の検査用のPodは、専用の最小イメージで動かす

このリポジトリの`cmd/cluster-verify-probe`を、他のコンポーネントと同じ方法でイメージにする（`make image-cluster-verify-probe`。`IMAGE_SERVICES`に含める）。`verify`は`--probe-image`でイメージを受け取る。指定が無ければ、接続先に何も作らず、Podが要る検査は`SKIP`にする。

- 理由: 検査の内容を自由に書け、同じイメージをレジストリに置けば、テナントのイメージの取得の確認にも使える見込みがある（未確認）。
- 影響: ビルドと配布の対象が1つ増える。接続先のノードが、このイメージを取得できる必要がある。
- 見送った案: 公開の汎用イメージをdigestで固定して使う（接続先から公開レジストリへの到達が要り、テナントのイメージの取得は別の仕組みになる）、既存のコンポーネントのイメージを流用する（多くはdistrolessで検査のコマンドを実行できず、本体に検査用の動作が要る）。

隔離の検査は、実装でEnvironmentのCRを2つ作る形にした。orchestratorが実際に生成するポリシーを確かめるためである。目印のラベルはCRに付け、NamespaceはCRを削除するとorchestratorが削除する（上の「通しの検査のEnvironmentが作るNamespaceも同じ扱い」の方法）。

## 更新（2026-11-29）: 「Platformへの通信」の確かめ方

### 発信元を分けて、TLSまで確かめる

`verify`の「Platformへの通信」は、宛先を使う側と同じ発信元から確かめる。ワークロード向けの入口（8002番）は、目印を付けた専用のNamespaceのPod（テナントの通信制限なし）から、公開の名前（443番と、テナントのNATSの4222番）は、検査用のEnvironmentのPodから試す。接続は、名前を指定したTLSで、サーバー証明書まで検証する。8002番は接続先の`platform-ca`、公開の名前は公的なルート証明書を使う。

- 理由: 8002番は、テナントからは`egressPortLimits`で拒否されるのが正しいので、1つの発信元では両方を判定できない。Traefikはどの名前でもTCP接続を受け付けるので、TCPだけでは名前の解決と経路しか分からない。
- 影響: クライアント証明書、トークン、経路は確かめない。公開の名前が公的な証明書を持たないPlatformは、不合格になる。実行には、接続先のNamespaceの作成と削除、ConfigMapの読み取りの権限が要る。
- 見送った案: 全部を専用のNamespaceから試す（テナントの経路が分からない）、TCP接続だけを確かめる、クライアント証明書のSecretを検査用のNamespaceにコピーしてmTLSで接続する（秘密鍵の写しが増える）。

## 更新（2026-11-29）: 通しの検査で動かすイメージ

### `--probe-image`を、既存のイメージのBuildとして動かす

通しの検査は、`--probe-image`を`source.type: image`のBuildにし、そのReleaseをworkerのApplicationとして動かす（利用者が選択）。

- 理由: Releaseは、Buildの`status.imageRef`が無いと動かない。ワークロードクラスタではbuild-controllerがBuildを処理するので、`verify`がstatusを書くと競合する。既存のイメージのBuildなら、build-controllerも確かめられる。
- 影響: `--probe-image`は、そのクラスタのbuild-controllerが受け付ける参照（許可されたレジストリで、digestで固定するか、認証なしでタグを解決できる）である必要がある。非公開のレジストリのイメージは、digestで固定すれば使える見込みだが、確認していない。Platformのレジストリのイメージは使えない。
- 見送った案: 通し用に別の公開イメージを受け取る（オプションと用意するイメージが増える）。


## 更新（2026-11-29）: Workload Identity、監視、通しの検査の通知

### 身元は、issuerの信頼までを確かめる

受け入れ検査の「身元」は、このクラスタが発行したトークンの署名とissuerを、iam-adminが受け付けることまでを確かめる。そのための運用者向けのRPCをIAMに足す。Bindingを使うWorkload Identityの交換と、テナントのイメージをPod自身のトークンで取得することは、受け入れ検査から外し、`activate`の後の確認手順にする（利用者が選択）。

- 理由: どちらもIAMが、そのクラスタに配置された実在のProjectを要求する。`STANDBY`のクラスタにはProjectが無い。交換の応答は拒否の理由を区別しないので、拒否の応答からも信頼は分からない。
- 影響: `existing`のクラスタで、kubeletのcredential providerの設定が漏れていても、`verify`は見つけられない。コンポーネントのイメージの取得は、「構成」のrolloutの確認に含まれる。
- 見送った案: `STANDBY`のクラスタに検査用のProjectを配置する仕組みを足す（配置、予約、削除、権限に手が入る）、2つを未実装のままにする（合格を記録できず、自動の切り替えが使えない）。

### 監視は、検査用のアラートを送って確かめる

`verify`は、そのクラスタのAlertmanagerに検査用のアラートを1件送り、通知先への送信の成功の数が増えて、失敗の数が増えないことを指標で確かめる（利用者が選択）。

- 影響: `verify`を実行するたびに、通知先に1通届く。指標で分かるのは、通知先が受け付けたことまでで、チャンネルに表示されたかは人が見る。
- 見送った案: 何も送らず、送信の実績と失敗の有無だけを見る（直前に壊れた通知先は、次のハートビートまで分からない）。

### 通しの検査が残す通知は、期限で打ち切る

notification-workerは、保存から24時間を過ぎても宛先の解決が`PermissionDenied`になるイベントを、失敗として確定する（利用者が選択）。削除したProjectのイベントにも効く。他のエラーは、期限なく再試行する。

- 見送った案: 検査用のProject IDを予約して取り込みで捨てる（通知の側に検査専用の分岐が入る）、変えない。


## 更新（2026-11-30）: `distribution: k3s`の接続

`join`の`k3s`対応の実装の前に決めた（すべて利用者が選択）。設計は[cluster-autoscaling-design.md](../design/cluster-autoscaling-design.md)の6.2と6.3にある。

- **`k3s`でも`kubeconfigFile`を指定する。** ファイルは利用者（将来は`create`）が用意する。理由: 指定できないと、`verify`の構成の検査と、以後の`join`の工程9が、そのクラスタを扱えない。見送った案: `join`がSSHで`k3s.yaml`を取得する（取得の処理が`verify`、`record-connection`、工程9にも要る）。
- **ノードに役割（`nodes[].role`）を書く。** 省略は`server`である。apiserverの設定と再起動は`server`だけに行う。見送った案: ノードで自動判定する、1台構成だけに対応する。
- **接続先のapiserverがPlatformの鍵を読むURLは、`platform.apiServerURL`に書く。** `k3s`では必須である。理由: 実行する端末のkubeconfigのURLは、トンネルのことがある。見送った案: `api-platform.<platform.domain>:6443`という名前の付け方で導く。
- **`registry-credential-provider`は、ビルド済みのファイルを`credentialProviderFile`で指定する。** 理由: `join`を実行するコンピュータにGoを要らなくする。`join`はarchだけを確かめる。版の取り違えは利用者の責任である。見送った案: `join`が`--repo`からビルドする。
- **非公開のレジストリは、`registry.host`と`registry.username`に書く。** トークンは、これまでの`secrets.registryPullToken`である。

## 更新（2026-11-30）: 一度もProjectを持っていないクラスタの削除

初回の`join`が工程6で失敗すると、`STANDBY`・未検査の登録が残る。取り除く手段が無いと、そのクラスタを捨てた場合に、別のクラスタの`join`と`verify`が通らなくなる（2026-11-30にKindで`join`の側を確認した）。削除のコマンドを作る（利用者が選択）。ADR-0146の6の「自動撤去はしない」は変えない。設計は[cluster-autoscaling-design.md](../design/cluster-autoscaling-design.md)の6.8にある。

- **`minerva-operator clusters remove <ID>`と、`RemoveCluster` RPC（人のOperatorだけ。監査する）。**
- **対象は、一度も`ACTIVE`になっていないクラスタだけである。** 登録の行は`STANDBY`に限る。`STANDBY`に戻る遷移は無いので、`STANDBY`はProjectを持ったことが無いことを表す。`STANDBY`から`DRAINING`にしたクラスタは対象外になる。
- **接続先のクラスタに接続しない。** クラスタが無くなった場合に使うので、設定ファイルを取らず、値ディレクトリとPlatformのkubeconfigを指定する。
- **順序は、project-adminの単独の適用、残りの接続の削除、登録の行の削除である。** 起動時の同期は、設定にあるクラスタを登録し直すので、行は後で消す。行は、設定に残っている間は`RemoveCluster`が削除を拒否する。
- **project-adminは、`default`と、クラスタの一覧にあるクラスタだけを`ACTIVE`にする（手動も自動も）。** 理由: 接続を外している間、行は`STANDBY`のままである。この間に検査済みの予備が`ACTIVE`になると、サービスが接続できないクラスタに新しいProjectが配置される。最初にproject-adminを適用して、この期間を無くす。
- **ノードに公開アドレスがあるクラスタは、他のorchestratorの制限を作り直してから消す。** 当初は削除を拒否していた。2026-12-01に利用者が実装を選択して改めた。内容は下の更新にある。
- **残るもの:** 信頼済みSAは登録を取り消すが、ServiceAccountとHydra clientは残る（削除のRPCが無い）。クライアント証明書は`Certificate`とSecretを削除するが、発行済みの証明書は期限まで有効である。Workload IdentityのHydraの付与は残らない。付与はBindingがある場合だけで、Bindingのissuerは配置先のクラスタから決まるためである。Bindingを持ったことがあるクラスタを削除する場合は、付与が残るので、対象を広げるときに扱う。

見送った案:

- 適用順の変更（工程6でproject-adminを最後にする）だけ: 工程7以降の失敗でも行が残る。
- 先に行を削除する: 有効化との競合は無いが、接続を外す前にproject-adminが再起動すると、行が登録し直される。RPCを直接呼んだ場合も同じである。
- 制限として記録するだけ。

## 更新（2026-12-01）: 公開アドレスがあるクラスタの削除

利用者が実装を選択した。設計と確認は[cluster-autoscaling-design.md](../design/cluster-autoscaling-design.md)の6.8にある。

- **残るクラスタの設定ファイルを、`join`と同じく`--connected-config`で受け取る。** 兼任の`default`は、常に対象である。公開アドレスが無いクラスタの削除は、これまでどおり設定ファイルを取らない。
- **制限は、残るクラスタの接続情報から作り直す。** 対象のアドレスを引き算すると、NATなどで共有するアドレスの制限まで外れるためである。
- **稼働中の制限が外れてよいのは、対象のアドレスと範囲が完全に一致するものだけである。** それを含む広い範囲の制限は、`join`が作ったものではないので拒否する。
- **登録の行があるのに接続情報が無いクラスタは、拒否する。** 外すアドレスが分からないためである。`join`は登録の前に接続情報を書くので、値ディレクトリの指定違いと扱う。
- **残るリスク:** 制限を外すと、残るクラスタのテナントは、そのアドレスの全ポートに届く。対象のマシンの撤去や通信の遮断は、運用者が行う。


## 更新（2026-12-03）: クラスタ一覧の書き込み権限と、JWKSのURL

- **クラスタ一覧（`ProjectPlatformAdminService.ListClusters`）を書ける主体は、iam-adminが信頼する鍵を決められる。** 対象は、project-adminと、ProjectのDBを書ける主体である。登録済みのissuerの`jwks_url`を差し替えると、iam-adminは差し替えた鍵で、そのissuerを名乗るトークンを検証する。Workload Identityと`ResolveProjectAgent`が偽れる。**この主体は、Platformの管理者と同格の信頼境界の内側にある。** 登録を書く主体は変えず、差し替えを防ぐ仕組みも足さない。Operatorと自動化のRPCは、接続の項目を書き換えられない（設計書6.9）。
- **iam-adminは、`https`でない`jwks_url`のクラスタを無視する（そのissuerは未知のissuerになる）。** 平文の取得は、経路上で鍵を差し替えられるためである。`IAM_ADMIN_CLUSTER_JWKS_ALLOW_HTTP=true`（Helmの`clusterJWKS.allowHTTP`）でだけ許す。開発用のスタックは、クラスタの鍵を所内のプロキシで公開するので、これを有効にする。公式に作るクラスタ（`join`、OCI）は`https`で、この設定は要らない。`oidc_issuer`は取得先ではなく識別子なので、この規則の対象にしない。
