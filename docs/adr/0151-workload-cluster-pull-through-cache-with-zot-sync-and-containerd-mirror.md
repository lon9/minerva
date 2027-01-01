# ADR-0151: ワークロードクラスタのpull-throughキャッシュは、zotのsync（onDemand）とcontainerdミラーで作る

**Date**: 2026-12-06
**Status**: accepted
**Deciders**: lon9, Claude
**Related**: [ADR-0097](./0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)・[ADR-0098](./0098-service-group-role-grants-with-declared-grantable-roles.md)・[ADR-0030](./0030-project-service-enablement.md)・[ADR-0132](./0132-derive-project-agent-principal-from-pod-token-for-kubelet-image-pull.md)・[ADR-0142](./0142-platform-outage-keeps-iam-endpoints-fail-closed-with-a-30-second-grace.md)

## Context

イメージのpull帯域はPlatformのzot（1か所）に集まる。ワークロードクラスタが増えると、各クラスタのノードが同じイメージを繰り返しPlatformから取る（OPS-08・D-4）。目的は**Platformのzotに集まるpull帯域を減らすこと**で、Platform停止中の新規Pod起動（可用性）は範囲外とする。

前提は変えない。zotはPlatformに1か所、Project単位の認可はADR-0132（PodのSAトークン→`registry-admin`が発行する短命bearerトークン、zotは署名のみ検証、`accessControl`なし）のまま。キャッシュを入れても、他Projectのイメージが読めてはならない。

2026-12-05のkindスパイク（[計画と結果](../spikes/zot-pull-through-cache-spike-plan.md)、zot v2.1.21）で、次を確認した。

- zotの`sync`（`onDemand: true`）は、`registry-admin`に手を入れずにbearer上流から取得できる（項目1）。
- キャッシュにも同じ`http.auth.bearer`を置くと、他Projectのトークンはキャッシュ済みでも401になり、拒否されたリクエストで上流への取得は走らない（項目2）。
- ノードのcontainerdの`hosts.toml`（ミラー）で、Podのイメージ参照もcredential providerも変えずに、Podのトークンがミラーへ渡る（項目3）。
- 上流が配るバイトは「イメージの種類数 × サイズ」になり、ノード数・再pull回数に依存しない。同時初回でも上流への取得は1.0倍（項目4）。
- 上流停止・キャッシュ停止のどちらでも、ダイジェスト指定のpullは止まらない（項目7）。

一方、設計に効く条件も見つかった（項目2・5・6）。キャッシュがpushを受けてしまう、既定のGCがダイジェスト指定のイメージを消す、容量（バイト）ベースの追い出しが無い、タグpullでダイジェストが変わる、など。

## Decision

各ワークロードクラスタに、zot 1台を**pull-throughキャッシュ**として置く。

1. **方式**: zotの`extensions.sync`（`onDemand: true`、上流=Platformのzot）と、ノードのcontainerdのミラー（`hosts.toml`）。イメージ参照は変えない。proxyモードの別実装や自作プロキシは使わない。
2. **sync資格情報**: **クラスタごとに専用の通常のServiceAccount**を1つ作る（信頼済みサービスとして登録しない。trusted claimが付き、信頼済みサービス用のRPCが呼べてしまうため）。
   - このSAを内部Projectの`registry-controllers`グループのメンバーにする。
   - Registryは`OnProjectServiceEnabled`で、従来のProject agentへのpullerに加えて、`GrantRoleToServiceGroup(puller)`でこのグループにpullerを付ける（ADR-0098。`PullerRoleName`は宣言済みで、IAMの変更は要らない）。
   - クラスタの追加は「SAを作ってグループへ入れる」だけで、有効化済みProjectのバックフィルは要らない。クラスタ単位の失効は、除名かSAの無効化で行う。
   - 資格情報（`client_id`/`client_secret`）はキャッシュzotのSecret（`credentialsFile`、キーは`host:port`）にだけ置く。クラスタのjoin時に作る（ADR-0147）。
3. **認可**: キャッシュにも上流と同じ`http.auth.bearer`と同じcertを置く。`accessControl`は使わない（ADR-0132のまま）。
4. **キャッシュzotの設定（必須）**: GCは有効のまま`storage.retention`で`deleteUntagged: false`（`keepTags`は`.*`）にする。これを外すと、ダイジェスト指定のイメージ（Minervaのdeploy経路）がGCで消え、帯域の削減が時間とともに失われる。ストレージはローカルディスクのPVC（PlatformのS3には置かない。書き込みがPlatformに戻る）。
5. **deployはダイジェスト指定のみ**。キャッシュ経由のタグpullは、マニフェストがOCIへ変換されてダイジェストが上流と変わるので、使わない前提とする。
6. **容量**: zotに容量ベースの追い出しは無い。追い出さず、大きめのPVCと使用率の監視・拡張で運用する（RUNBOOK）。満杯のときは、キャッシュを空にして作り直す（再取得は上流の帯域になる）。
7. **pushの扱い**: キャッシュは読み取り専用にならない（publisherのトークンでblob upload開始が202で通る）。ワークロードクラスタのノードが持つのはpull専用トークンなので通常は起きないが、キャッシュへの到達元をそのクラスタのノードに絞る（NetworkPolicy）。前段でPOST/PUT/PATCH/DELETEを拒否する層は、必要になるまで足さない。
8. **障害時**: キャッシュの停止は即時に、ハングは約90秒の遅延で、containerdが上流へ落ちる。ハングの遅延は、キャッシュのreadinessを短い間隔で見てServiceから外すことで縮める。
9. **導入時期**: **2クラスタ目の前に入れる**（OPS-08）。実装は設定とチャートが中心で、Goの変更は`registry`の`OnProjectServiceEnabled`と、join時のSA作成のみ。

## Alternatives Considered

### Alternative 1: sync資格情報を、`registry-admin`の「Project横断pull」専用経路にする
- **Pros**: Projectの有効化に左右されず、クラスタ単位で全Projectを載せられる
- **Cons**: 認可モデルに新しい権限を足す。資格情報が漏れると、**上流へ直接、全Projectの読み取り**ができる（有効化済みProjectに限る案より広い）
- **Why not**: 既存のADR-0030・0098の自己申告とグループで同じことが足りる。範囲は「Registryを有効にしたProject」に収まる

### Alternative 2: クラスタごとのSAを、有効化済みの全ProjectにRoleBindingで直接付ける
- **Cons**: クラスタ追加のたびに有効化済みの全Projectへバックフィルが要る
- **Why not**: ADR-0098のAlternative 1と同じ理由

### Alternative 3: キャッシュ専用のグループ（`registry-cache-syncers`）を作る
- **Pros**: `registry-controllers`への将来の付与が、sync SAに及ばない
- **Cons**: `GrantRoleToServiceGroup`の付与先は呼び出し元サービスのグループに固定（ADR-0030・0098の自己申告の原則）。付与先を指定できるようにすると、この原則を崩す
- **Why not**: `grantable_roles`はpullerだけなので、いまの範囲は変わらない。`registry-controllers`に権限を足すときは、sync SAへの影響を確認する運用ルールで足りる

### Alternative 4: イメージ参照をキャッシュのホスト名へ書き換える
- **Cons**: Orchestratorがイメージ参照を組み立て直す。キャッシュが落ちたときの上流への自動フォールバックも失う
- **Why not**: containerdのミラーで、参照もcredential providerも変えずに通り、フォールバックも付いてくる

### Alternative 5: `distribution/distribution`のproxyモード、自作プロキシ
- **Why not**: zotのsyncが通ったので、比較する必要がなくなった

## Consequences

### Positive
- 上流のpull帯域が、ノード数と再pull回数に依存しなくなる
- 認可は上流と同じ検証で、キャッシュ済みでも他Projectは401
- キャッシュは単一障害点にならない。上流が止まっても、キャッシュ済みのダイジェスト指定のPodは遅延なしに起動できる（ADR-0142の部分的な改善。トークン発行がPlatformの`registry-admin`にある限り、新規Pod全般の可用性は範囲外のまま）
- クラスタ追加が「SAを作ってグループへ入れる」だけで済む

### Negative
- sync資格情報がワークロードクラスタに置かれる。漏れると、**クラスタのキャッシュ経由でなく上流へ直接**、Registryを有効にした全Projectのpullができる。ADR-0132の「ノードの漏洩は、そのPodのProjectに限る」より弱い
- キャッシュがpushを受ける。到達元の制限（NetworkPolicy）で緩和するだけで、zot自体は読み取り専用にならない
- 容量は運用項目になる（監視・拡張・作り直し）
- 上流で削除したイメージ（削除済みProjectを含む）は、キャッシュに残る。読めるのはそのProjectのpullerトークンを持つ者だけなので、認可の穴ではなく容量の問題
- Registryを有効にした既存Projectへは、導入時に一度だけ付与する（ADR-0098は再同期を実装しない。未リリースなので1回限りのスクリプトで済ませる）

### Risks
- `registry-controllers`に将来権限を足すと、sync SAにも及ぶ。ADR-0098の§4（サービス専用ロールを使い、既存ロールへ権限キーを足す）に従い、このグループへ付与するロールの追加はレビューで確認する
- ハング時に約90秒遅れる。readinessでServiceから外す。実クラスタ間の経路では未確認

### 未確認（実装時に確認する）
- 期限切れトークンの拒否（署名改ざんと同じ検証経路。TTLを待つ試験は省略した）
- 満杯時の404で、containerdが上流へ進むか（401では確認済み）
- Build Pod（BuildKit）がpushするマニフェストの形式（DockerかOCIか）
- 実クラスタ間の経路（他クラスタのノード=`world`）でのCilium許可。スパイクは同一クラスタ内で、専用のNetworkPolicyを足した
- 資格情報のローテーション手順
