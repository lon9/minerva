# ADR-0080: テナントの既定ホスト名はスラッグ＋ハッシュ接尾辞とし、ワイルドカード証明書と専用entryPoint・別ドメインで公開する

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[ADR-0071](0071-flagger-for-release-rollout-with-traefik-ingressroute.md)はテナントのトラフィックをTraefikの`IngressRoute`で受けると決めたが、公開ホスト名の付け方とTLSの扱いは未決だった。設計書は「Application名から機械的に生成する既定ルール」とだけ書き、Routing Service（カスタムドメイン、cert-manager連携）はスコープ外のまま残っている。

前提は次の通り。

- 現在Traefikのpublic entryPointはコントロールプレーンのAPI用で、ForwardAuth・レート制限が掛かる（[control-plane-architecture.md](../architecture/control-plane-architecture.md)）。テナントのトラフィックを同じ入口に混ぜると、ルーティングとmiddlewareの境界が曖昧になる
- ApplicationのIDはUUID由来でホスト名に向かない。Environment名・Project名は文字種の制約がないTEXT（[application-execution-design.md](../design/application-execution-design.md) 3.0節）
- 省リソース優先。Applicationごとの証明書発行・失効管理は避けたい
- テナントのアプリがConsole/APIと親ドメインを共有すると、Cookieの上書き等でConsoleのセッションを攻撃できる

## Decision

### 1. 既定ホスト名は`<slug>-<hash>.<apps-domain>`とする

- `Application.spec.slug`（新設、作成時にユーザーが指定、作成後は不変）は、DNS-1035ラベル（英小文字始まり）で最大40文字とする。Environment内で一意にする
- `<hash>`は、`application_id`のSHA-256の先頭6桁（16進）とする。Application Serviceが作成時に計算し、`Application.status.hostname`に記録する（例: `myapp-3fa9c1.apps.example.com`）。ホスト名は作成後に変わらない
- ホスト名は全体でも一意でなければならない。Application Serviceは作成時に、他Applicationの`status.hostname`（CRDのlabel `paas.dev/hostname`）との衝突を検査し、衝突したら別のハッシュ（`application_id`に連番を加えて再計算）を選ぶ。競合した場合の最後の防御として、Orchestratorが衝突を検知して`Ready=False`（reason: `HostnameConflict`）にする
- `slug`と`<hash>`の全体は63文字以内のDNSラベルに収める（40＋`-`＋6＝47文字）
- `<apps-domain>`（`apps.<domain>`）は、設定`PLATFORM_APPS_BASE_DOMAIN`（必須）で与える。マルチクラスタでは、この値をクラスタごとのサブドメインにする（「6. マルチクラスタでの名前空間」）

### 2. TLSはワイルドカード証明書1枚をTraefikの既定証明書にする

- cert-managerのDNS-01で`*.<apps-domain>`を1枚発行し、Traefikの`TLSStore`（`default`）の既定証明書にする。Orchestratorが生成する`IngressRoute`は`tls: {}`のみ指定し、Applicationごとの証明書や`Certificate`は作らない
- 発行はDNSプロバイダのAPI資格情報を必要とする。この資格情報とcert-managerの運用はインフラ構築側の責務とする
- HTTPは、`appshttp`上の最低優先度（`priority: 1`）のルーター（`redirectScheme`）でHTTPSへリダイレクトする。entryPointレベルのリダイレクトはルーターより先に効き、カスタムドメインのACME HTTP-01チャレンジ経路（`/.well-known/acme-challenge/`）も飛ばしてしまうため使わない（ADR-0105）

### 3. テナント専用のentryPoint`apps`を同じTraefikに追加する

- コントロールプレーンのpublic/internalとは別のentryPoint（`apps`、443）とする。middlewareもコントロールプレーンのものとは共有しない
- `apps`にはentryPoint単位のForwardAuthを付けない（アプリ自身の認証は利用者の責務。Projectに閉じた非公開Applicationはv1で提供しない）。**[ADR-0122](./0122-application-access-auth-iam-or-public-via-forwardauth.md)で、Applicationごとに`IAM`モードを選べるよう置き換えた**（既定は`IAM`。per-routerのForwardAuthで、entryPoint自体は変えない）
- `apps`には、プラットフォーム共通の既定のレート制限・リクエストボディ上限を適用する（具体値は実装時に決める）
- `IngressRoute`は`entryPoints: [apps]`のみを指定し、`Host(<status.hostname>)`だけにマッチさせる。Traefikは`allowCrossNamespace=false`とし、Orchestrator以外がテナントNamespaceへIngressRouteを作れないようにする（テナントはK8s APIへ到達しない）
- Traefik自体をテナント用に別Deploymentへ分離することはv1では行わない。負荷や障害の波及が問題になった時点で再検討する

### 4. apps-domainはConsole/APIのドメインと親ドメインを共有しない

`apps-domain`はConsole・APIとは別の登録ドメイン（またはPublic Suffix Listに載るドメイン）とする。同一の親ドメイン下に置く場合は、Console/APIのCookieを必ずhost-onlyとし、`Domain`属性を付けない。

### 5. カスタムドメインは本ADRの対象外

カスタムドメイン・利用者持ち込みの証明書はRouting Serviceで扱う（スコープ外のまま）。既定ホスト名は、カスタムドメインが追加されても、常に有効なまま残す。

### 6. マルチクラスタでの名前空間（2026-10-06追記、[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）

ホスト名の名前空間はクラスタごとに分ける。ワークロードクラスタ`<cluster>`のApplicationの既定ホスト名は`<slug>-<hash>.<cluster>.apps.<domain>`（例: `myapp-3fa9c1.c1.apps.example.com`）とする。

- **基底ドメインはクラスタごとのOrchestrator設定**: `PLATFORM_APPS_BASE_DOMAIN`にクラスタ固有の値（`c1.apps.<domain>`）を与える。ホスト名を組み立てるのはOrchestratorだけ（Application Serviceは基底ドメインを知らない）なので、コード変更は要らない。Projectは別クラスタへ移さない（ADR-0097）ため、ホスト名は作成後も変わらない。単一クラスタ構成（Platform兼ワークロード）は従来の`apps.<domain>`のままでよい
- **一意性はクラスタ内の検査で足りる**: ホスト名にクラスタが含まれるので、クラスタ間の衝突は起きない。Application Serviceの作成時検査（label`paas.dev/hostname`のlist）とOrchestratorの`HostnameConflict`は、いずれも自クラスタのCRDだけを見る現状のまま正しい。全クラスタ横断の一意性検査やホスト名の中央台帳は設けない
- **DNSと証明書はクラスタ単位**: 各クラスタが`*.<cluster>.apps.<domain>`のワイルドカードを自クラスタのcert-manager（DNS-01）で1枚発行し、自クラスタのTraefikの`TLSStore`既定証明書にする。DNSは`<cluster>.apps.<domain>`のゾーンをクラスタ単位に委譲（またはその範囲に限定した資格情報）にし、cert-managerに渡す資格情報の権限と、ワイルドカード鍵が漏れたときの影響をそのクラスタに閉じる（「Negative」の鍵漏洩の範囲が`*.apps`全体から1クラスタに縮まる）。ワイルドカードDNSのレコード`*.<cluster>.apps.<domain>`は、そのクラスタのTraefik（`apps` entryPoint）のLBに向ける
- **Cookieの分離（公開前の前提条件）**: クラスタごとのサブドメインにすると、同一クラスタのアプリ同士が`<cluster>.apps.<domain>`を親ドメインとして共有する。悪意あるアプリが`Domain=<cluster>.apps.<domain>`のCookieを設定すると、同じクラスタの他テナントのアプリに送られる。これを防ぐため、**公開前に各クラスタの`<cluster>.apps.<domain>`をPublic Suffix Listに登録する**（または、クラスタごとに別の登録ドメインを使う）。クラスタの追加手順にPSL登録を含める。登録が済むまでは、同一クラスタのテナント間でCookieが共有されうる状態を、未公開の開発環境に限って許容する
- **クラスタIDはDNSラベルとして有効な値にする**: DNS-1035ラベル（英小文字始まり、英数字とハイフン、63文字以内）。クラスタ一覧の登録時に検証する

**2026-12-01の訂正:** 上の「Cookieの分離」の「または、クラスタごとに別の登録ドメインを使う」は、要件を満たさない。クラスタ間は分かれるが、同じクラスタのアプリは親ドメインを共有したままで、Cookieを共有できる（Chromiumで確認）。ワイルドカードのルール`*.apps.<domain>`はChromiumで要件を満たした。PSLは小規模な利用の申請を断る方針である。詳細は[設計書8.1](../design/cluster-autoscaling-design.md)。

**2026-12-01の決定（利用者が選択）: PSLに登録が無ければ、互いに信頼できる利用者に限る。** 上の「公開前に登録する」と「未公開の開発環境に限って許容する」を、次に置き換える。インターネットへの公開の有無では分けない。

- アプリのホスト名の分離がPSLに無い間は、そのアプリ用のドメインを使うインストールで、アプリをデプロイできる全員が、互いに信頼できなければならない。範囲はクラスタ単位ではない。あるクラスタのアプリは、登録ドメインを指定したCookieを置けて、同じ登録ドメインの下の別のクラスタのアプリにも届く。
- この場合、アプリ用のドメインは専用の登録ドメインにする（社内専用の名前なら、他のシステムと親を共有しないドメイン）。ConsoleやAPIを含む他のシステムを、その下に置かない。4で認めている「同じ親でhost-onlyのCookie」は、この場合には認めない。
- 互いに信頼できないテナントを受け入れるのは、PSLの登録がブラウザに反映された後である。1行の`*.apps.<domain>`でよい（確認したのはChromiumだけ）。`apps.<domain>`を直接使うクラスタがある場合に要る行は、決めていない（設計書8.1）。登録で分かれるのはアプリのホストで、Consoleには4の条件が引き続き要る。
- 残るリスク: 信頼できる利用者の間でも、1つのアプリが侵害されると、他のアプリに親ドメインのCookieを置ける。アプリは、`Domain`を指定しないCookieと、`__Host-`で始まる名前を使うと影響を減らせる。
- 運用の条件であり、minervaは検査も強制もしない（Project の作成や利用者の招待は、この条件を確かめない）。

## Alternatives Considered

### Alternative 1: グローバルで一意なサブドメインを早い者勝ちで取る
- **Pros**: URLが読みやすい
- **Cons**: 名前の占有・返却・不適切な名前の審査が必要になる
- **Why not**: 運用負荷が大きい

### Alternative 2: 不透明なIDのみ
- **Pros**: 実装が最小
- **Cons**: URLからどのアプリか分からない
- **Why not**: スラッグ＋ハッシュで同程度の単純さのまま可読性が得られる

### Alternative 3: ホストごとにHTTP-01で証明書を発行する
- **Pros**: DNSプロバイダのAPI資格情報が不要
- **Cons**: Applicationごとの発行・失効管理が必要で、Let's Encryptのレート制限にも当たりやすい
- **Why not**: ワイルドカード1枚の方が単純で、Orchestratorが証明書に関与しなくて済む

### Alternative 4: テナント用にTraefikを別Deploymentに分離する
- **Pros**: 分離が最も強い
- **Cons**: 追加のプロセスとリソースが必要
- **Why not**: 省リソース方針。専用entryPointで境界は引けるので、必要になってから分離する

### Alternative 6: マルチクラスタでも共通の`*.apps.<domain>`を使い、アプリごとのDNSレコードで各クラスタへ向ける（2026-10-06）
- **Pros**: ホスト名にクラスタが現れない。PSL登録が1回で済む
- **Cons**: 全クラスタ横断のホスト名一意性検査が必要（同じslugが多いと6桁ハッシュは衝突する）。Application数と同数のDNSレコードの管理と反映遅延。同じワイルドカード鍵を全クラスタが持つ
- **Why not**: 実装と運用が重く、鍵漏洩の影響範囲も広がる。共通名前空間にして入口でホスト名→クラスタを振り分ける案も、Routing Service相当の新規コンポーネントが要るため採らない

### Alternative 5: コントロールプレーンのpublic entryPointにテナントを同居させる
- **Pros**: 構成が最小
- **Cons**: ForwardAuth・レート制限などのmiddlewareの境界が曖昧になる
- **Why not**: 誤設定でテナントのトラフィックにコントロールプレーンの設定が及ぶ、またはその逆になりうる

## Consequences

### Positive
- Orchestratorが証明書を扱わず、Applicationの増減で証明書の運用が増えない
- テナントの入口とコントロールプレーンの入口が設定として分かれる
- ホスト名が一意で、名前の占有・返却の運用が要らない

### Negative
- ワイルドカード証明書の秘密鍵が漏れると、`*.apps`配下すべてが影響を受ける。鍵の保護とローテーションは運用側の責務になる
- DNS-01のため、DNSプロバイダのAPI資格情報をcert-managerに渡す必要がある
- Projectに閉じた非公開Applicationをv1で提供できない
- 同じTraefikを共有するので、テナントの高負荷がコントロールプレーンの入口に影響しうる

### Risks
- ハッシュ衝突（6桁＝約1,600万通り）による`HostnameConflict`。作成時の検査と再計算、Orchestratorでの検知で対処するが、検査と作成の競合は実装時にテストで固定する
- 既定のレート制限・ボディ上限の値が不適切だと、正常なアプリを阻害する。値は実装時に決め、変更を容易にする
- `apps-domain`が親ドメインを共有した場合のCookie攻撃。デプロイ前チェック項目に含める
- Traefikの`TLSStore`既定証明書とFlaggerの`TraefikService`の組み合わせは、実機で検証した（2026-09-30、[スパイク計画](../spikes/application-execution-spike-plan.md)の項目8）。`IngressRoute`を`tls: {}`のみにしても、canary中（weight 25/50）も証明書エラーなく接続できた。cert-managerからの発行と専用entryPoint `apps`は未検証
