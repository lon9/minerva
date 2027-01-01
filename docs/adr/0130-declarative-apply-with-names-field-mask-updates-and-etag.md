# ADR-0130: 宣言的な`minerva apply`を、名前による同一性・FieldMask更新・etagで実現する

**Date**: 2026-11-01
**Status**: accepted
**Deciders**: lon9, Claude

## Context

システム構成をマニフェスト（YAML）で宣言し、`plan`で差分を見て`apply`で反映したい。AIが生成した構成案を、検証可能で実行可能な成果物にする用途（AIによるアーキテクチャ設計。[ADR-0128](0128-ai-credentials-byok-in-dedicated-ai-service.md)の`ai`サービス）も見込む。現状のAPIを横断して調べた結果、マニフェスト化の前提が揃っていない。

1. **名前で引けるものが少ない**。Applicationの`slug`、Functionの`slug`、Topic／Subscription／Bucketの`name`、Environmentの`name`は一意だが、`Get`がidを要求するものが多い（Bucketのみ名前で`Get`できる）。Database、Job、WORKERのApplicationには、ユーザー指定の一意キーが無い（`display_name`は重複できる）。
2. **識別子はランダムな`<prefix>-<10文字>`で、Kubernetesのオブジェクト名にも使われる**（`pkg/workloadid`）。UUIDは数字で始まりうるためDNS-1035のService名に使えず、この形式になっている。
3. **`labels`／`annotations`がAPIに無い**。管理対象の印が無い。
4. **Updateの意味が不揃い**。空や省略なら維持（Application）、`settings`の丸ごと置換（Function、Job）、`FieldMask`（Database）、Update無し（Topic、Subscription、Bucket、CustomDomain）。「省略なら維持」は値を消せないので、宣言的な更新に使えない。
5. **変更不可のフィールドが、protoのコメントにしか書かれていない**（Applicationの`slug`と`kind`、Functionの`slug`など）。
6. Kubernetes保存のリソースの名前の一意性は、確認してから作る方式（`hostalloc.SlugInUse`）で、競合に負けた側を事後に判定する仕組み（`hostalloc.LostSlugRace`）があった。後者は決定8で予約オブジェクトに置き換えた。更新の競合に対する仕組みは無い。

minerva自身が`apply`を持つことを優先し、Terraform providerやPulumiは対象にしない（要求が無く、[cli-sdk-design.md](../design/cli-sdk-design.md)でもYAGNIとされている）。

## Decision

1. **`minerva apply -f`と`minerva plan -f`をCLIに置く**。SDKの上に作り、サーバーに「望ましい状態」を保存しない。**状態ファイルは持たない**。毎回、ライブの状態を`Get`／`List`で読んで差分を出す。確認のプロンプトはCLIの責務で、SDKは持ち込まない（cli-sdk-designの方針どおり）。
2. **マニフェストの形**は`apiVersion`／`kind`／`metadata`（`name`、`project`、`environment`）／`spec`。`spec`はprotoのCreate／Updateリクエストに対応し、**スキーマはprotoから生成する**（手書きしない。[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)と同じ発想）。`project`と`environment`はCLIのフラグでも上書きでき、同じファイルを複数の環境に適用できる。
3. **同一性は`kind`＋スコープ＋`name`**。サーバーのidは変えない（Kubernetes名、Deployment名、CNPGのCluster名に使われているため）。`name`はidとは別の、ユーザー指定の一意キーである。`List`に`name`フィルタを足し、名前→idの解決に使う。`Get`はidのままにする。
4. **名前の一意スコープ**:

   | リソース | 範囲 |
   |---|---|
   | Environment／Topic／Bucket | Project内 |
   | Subscription | Topic内 |
   | **Application／Function** | **Environment内で共有の一つの名前空間（WORKERを含む）** |
   | Database／Job | Environment内（種別ごと） |
   | CustomDomain | グローバル（ホスト名） |

   Application／Functionの`slug`は`name`に統合する。`name`はDNS-1035ラベル（40文字以内、先頭は英字）で、作成後は変更不可、全種別で必須（WEB必須・WORKER空という条件は廃止）。デフォルトホスト名は`name`から作る。Database／Jobには`name`を新設する。
5. **Updateは`FieldMask`方式に統一する**（Google AIP-134型）。リクエストは`resource`と`update_mask`を持ち、`*`は全置換。「空や省略なら維持」の方式は廃止する。部分更新（CLIのフラグ）は変えたい項目だけをmaskに入れ、`apply`はマニフェストが所有する全項目をmaskに入れる。
6. **変更不可のフィールドをprotoのオプションで機械可読にする**（`paas.mcp.v1.field`と同様の形）。変更不可の項目をmaskに含めて値を変えるリクエストは、サーバーが`FAILED_PRECONDITION`で拒否する。現在値と同じなら無視する。`plan`は変更不可の差分を「置換（削除→作成）」として警告し、`apply`は**既定で置換を拒否**する（`--allow-replace`を明示）。データを持つリソース（Database、Topic、Bucket）は、さらにリソース名の再入力を求める。
7. **Updateを足すもの／足さないもの**:
   - **Topic**: `retention_seconds`、`max_bytes`、`max_msg_bytes`を`FieldMask`で更新できるようにする。
   - **Subscription**: `ack_wait_seconds`、`max_deliver`を同様に。`start_from`は変更不可。
   - **Bucket**: 設定は完全に変更不可。参考用の`environment_ref`はマニフェストのスキーマから外す。ただし決定16の`labels`だけは`UpdateBucket`（`FieldMask`で変更できるのは`labels`のみ）で変更できる。
   - **CustomDomain**: 紐づけ先の変更は変更不可（置換）として扱う。`labels`だけは`Bucket`と同様に`UpdateCustomDomain`で変更できる。
   - TopicとSubscriptionは、NATS JetStreamが上限値と`ack_wait`／`max_deliver`を後から更新できることを、スパイクで先に確認する。
8. **競合の扱い**:
   - 作成の競合: Postgres保存のリソースは既存のUNIQUEで守られている。Kubernetes保存のリソース（Application、Function、Job、Database）は、**決定的な名前の予約オブジェクト**で守る（`pkg/namereserve`）。本体を作る前に、`name-<scope>-<name>`という名前のLeaseを作る。apiserverの`Create`は原子的なので、2つ目は必ず`AlreadyExists`になり、負けた側は本体を作らずに重複エラーを返す。`scope`はApplicationとFunctionで共通の`workload`、Jobは`job`、Databaseは`database`。Leaseには本体の予定名を書き、本体を作った後でそれを持ち主（`ownerReference`）にするので、本体が消えればGCがLeaseも消す。作成者が予約と本体の作成の間で死んだときは、本体が存在せず1分以上たった予約を次の作成者が引き継ぐ。`hostalloc.NameInUse`は早期の拒否として残す。
   - 当初は、作成後に再度`List`して`creationTimestamp`の新しい側が自分を消す事後判定（`LostSlugRace`）で足りるとしたが、実クラスタで誤りと分かった（Phase 0 S3、Phase 4）。`creationTimestamp`は秒精度で、同じ秒の中は名前順でしか決められない。先発が後発の存在前に自分だけを見て確定した後、後発が名前順で「自分が勝ち」と判定すると、両方が残る（Jobの8並行で約半数の回）。`resourceVersion`で比べる案も、更新のたびに進むため使えない。
   - 更新の競合: 各リソースに`etag`（Kubernetesの`resourceVersion`相当）を返し、`Update`が受け取る。`plan`が読んだ`etag`を`apply`が付け、食い違えば`ABORTED`で失敗して再計画を促す。作成が`AlreadyExists`になったら、再読込して再計画する（冪等）。プロジェクト単位のロックは持たない。
   - **etagは必須**（2026-12-14改定、リポジトリ所有者の決定）。当初は空のetagを無条件の更新としていたが、etagを持たないエージェントや部分更新のCLIが、読んでいない変更を黙って上書きできた。etagを持つ更新（Application、Job、Function、Environment、Topic、Subscription、Database、KVStore、Secret）は、etagが無ければ`INVALID_ARGUMENT`、古ければ`ABORTED`で、どちらも次の行動（読み直す）を返す。CLIの`update`は読んでから送り、`ABORTED`なら読み直して再試行する（5回まで）。Kubernetes保存のリソースは、状態の書き込みでも`resourceVersion`が進むため、設定を誰も変えていなくても`ABORTED`になることがある。
   - **対象の追加**（2026-12-14、リポジトリ所有者の決定）: テナント向けの`update_mask`を持つ`Update*`すべてに広げ、Project、CustomDomain、Bucket、CustomRole、監査の保持ポリシー、AIの資格情報、通知の宛先を足した。通知の宛先とAIの資格情報は、要求が共通の運用者向けの更新も必須になる。
   - **追加分のetagの作り方**（2026-12-14、実装時の判断。範囲の決定とは別）: 版ではなく**更新で変えられる値のハッシュ**にする（`etag.FromContent`）。版にできる列が無いもの（`roles`、`custom_domains`）、利用者が何も変えていなくても`updated_at`が進むもの（配信の失敗、疎通の確認）、行がまだ無いもの（既定の保持ポリシー）があるためである。書き込みは「読んだ値のままなら更新する」条件を付けた1文にする（BucketはKubernetesの競合で読み直して照合する）。変えて元に戻した場合は一致するが、呼び出し側が見た値と同じなので問題ない。スキーマは変えていない。
9. **シークレットはマニフェストに値を書かず、Secret Serviceの版を参照する**（2026-12-08改定、[ADR-0153](0153-secret-service-postgres-secretbox-versioned-secrets-read-via-workload-identity.md)）。
   - `Config`は`spec.secretRefs`（環境変数名・Secret名・版番号）だけを持つ。値は`apply`を通らない。
   - 参照はそのまま比較できる。値を変えるときはSecretに版を足し、マニフェストの版番号を上げる。同じマニフェストなら差分なしで、冪等になる。
   - 当初は`valueFrom`で環境変数の値を送り、利用者が書く`secretsVersion`で変更を指示していた。インラインのシークレットの廃止に伴い、`valueFrom`・`secretsVersion`・`apply --rotate-secrets`を削除した。
   - 参照の一覧は名前順にそろえて比較する（サーバーが名前順で返すため）。
   - `kind: Secret`は、Secretがあることと`description`だけを宣言する（2026-12-08追加）。値と版は書けない。Project直下のリソースで、`secretRefs`が参照するConfigより先に適用する。
   - 作りたてのSecretには版が無いので、それを参照するConfigは作れない。`plan`はその旨を警告し、版を足してから`apply`し直す。
   - 削除はソフトデリートで、`--prune`でも名前の再入力を求める。削除済みで名前が予約されたSecretを宣言すると、`plan`が復元の方法を示して失敗する。
10. **初期の対象と除外**:
    - 対象: 状態を表すリソース（Environment、Application、Function、Job、Database、Topic、Subscription、Bucket、CustomDomain、Config、Secret（メタデータのみ、決定9））。
    - 除外: Buildなどのイベント型。Releaseは独立した対象にせず、Applicationの`release`項目として宣言する（決定15）。
    - 対象に`ServiceAccount`、`Role`、`RoleBinding`、`WorkloadIdentityBinding`を足した（2026-12-22、[ADR-0180](0180-manifests-declare-iam-resources-bound-only-within-the-same-manifest.md)）。`prune`と`export`の対象ではない。
    - `prune`（マニフェストに無いものを消す）は、管理対象の印（`labels`）が要るので、この決定の範囲に含めない。決定16で定める。
11. **Terraform provider、Pulumiは対象外**。ただし名前、`FieldMask`、変更不可の印、`etag`は、これらを後から作る際にも必要な前提で、無駄にならない。
12. **AIとの接続**: AIによる設計機能は、マニフェストを生成して`plan`（読み取りのみ）で検証し、結果をAIにフィードバックして自己修正させる。**適用は人が行う**（[ai-service-design.md](../design/ai-service-design.md) §10の方針）。
13. **差分エンジンは`sdk/go`のライブラリとして実装し、CLIと`ai`が直接使う**。WebUIからの適用は、状態を持たない`manifest`サービス（`PlanManifest`／`ApplyManifest`）を**第2段階として別のADRで設ける**。それまでConsoleは、AIの提案とplanの結果の表示までとし、適用はCLIのコマンドで行う。CLIと`ai`は`manifest`サービスに依存しない（サービスが止まってもCLIの`apply`が使えるようにし、有効化の組み合わせを増やさないため）。
14. **依存関係の待ちは、辺ごとの短い上限だけとする**。リソースの作成は非同期のものがあり、たとえばSubscriptionの作成にはACTIVEなTopicが要る。`apply`は、依存先が要件の状態になるまで依存の辺ごとに短い上限（既定60秒）で待つ。超えたらそのリソースを`pending`として報告して止め、再実行で続きから収束させる。依存の無いリソースの準備完了や、リソース全体の完了は待たない（完了は利用者がConsoleや`get`で確認する）。待ちの合計は、アクセストークンの寿命（10分）に収める。
15. **Applicationのマニフェストに`release`項目を持たせる**。動かす内容（イメージのダイジェスト、ロールアウト戦略、参照するConfig）を宣言でき、`apply`はApplicationの`active_release_ref`が指すReleaseと異なるときだけ`CreateRelease`に変換し、続けて`PromoteRelease`で有効化する（2026-12-22改定。指しているReleaseが無いか失敗している場合も作る。作成だけで有効化していないReleaseは、比較にも有効化にも使わない。`container`や戦略が宣言と違うものを本番に出さないためである）。イメージは外部イメージの許可リストとダイジェスト固定に従う（[ADR-0088](0088-external-image-allowlist-with-digest-pinning.md)）。Gitのpushによる自動ビルド（`auto_build`）を使うApplicationは`release`を書かない。詳細な形はPhase 0の調査（Releaseの宣言）で決める。

16. **`prune`は、管理対象の印（`labels`）を持つリソースだけを消す**（2026-11-23）。
    - **印**: Environment、Application、Function、Job、Database、Topic、Subscription、Bucket、CustomDomainに`labels`（`map<string,string>`）を足す。書き込めるのは予約キー`paas.dev/managed-by`だけで、サーバーが他のキーを拒否する（自由な`labels`の仕様は、要求が出るまで決めない）。キーは、既存の内部ラベル（`paas.dev/...`）に揃える。Kubernetes保存のリソースは、CRDの`metadata.labels`にそのまま載せる。値は`apply`が付ける識別子で、`--manager <id>`で明示し、既定はProject単位の識別子とする。
    - **採用（adopt）は明示**: 印の無い同名リソースは、既定では更新だけを行い、印を付けない。`apply --adopt`を渡したときだけ印を付ける。暗黙に付けると、手で作ったものが気づかないうちに削除対象になる。`minerva export`の出力には印を含め、`export`→`apply --adopt`で取り込めるようにする。
    - **削除の対象**: 同じスコープ（ProjectまたはEnvironment）内で、`managed-by`が自分と一致し、マニフェストに無いものだけ。印の無いもの、他のmanagerのものは消さない。
    - **明示フラグ**: `apply --prune`。`plan --prune`で削除を事前に表示する。削除の順序は依存の逆順（Subscription→Topic、Application→Environmentなど）。
    - **Environmentは既定で対象外**: 配下が全部消えるため、`--prune-environments`を別に要する（`--prune`と併用のみ）。候補は、`managed-by`が自分と一致し、マニフェストが宣言も使用もしていないEnvironment。配下に自分の印が無いリソース（印なし、他のmanager）が1つでもあれば常に拒否し、上書きのフラグは設けない。自分の印のものはEnvironmentと一緒に消える。名前の再入力は`--yes`でも省略できない。
    - **段階導入**: `labels`のprotoの変更は全種別に一度に入れる。`prune`の有効化は、第1段階がApplication／Function／Job／CustomDomain、第2段階がDatabase／Topic／Subscription／Bucketとする。後者は、リソース名の再入力（決定6）を必須にする。
    - **Configは対象外**: Configは名前で束ねた追記型の`ConfigRevision`の集まりで、Config全体を表すオブジェクトも削除RPCも無い。消すと実行中のReleaseが参照するrevisionを壊す恐れもあるため、`labels`も`prune`も対象にしない（マニフェストから消えてもrevisionは残る）。
    - **歯止め**: マニフェストが空、またはパースに失敗したときに全消しされないよう、削除が管理対象の半数を超えるときは`--force-prune`が無ければ止める。
17. **Configの`kvRefs`・`databaseRefs`はストアを名前で参照する**（2026-12-09）。APIの`kv_id`・`database_id`は作成後に決まるidで、マニフェストでは決められないため、そのままだとKVStore／Databaseと同じマニフェストに書けず、`apply`を2回に分けてidを書き込むことになる。マニフェストでは同じ項目（`kvId`・`databaseId`）に**同じEnvironmentのKVStore／Databaseの名前**を書く。`plan`／`apply`が名前をidに解決し（マニフェストで宣言されて未作成のものは作成後に解決する）、依存の辺はConfigの後ろに引く。`export`はidを名前に戻して書く。サーバーとprotoは変えない。idを直接書く形は残さない（未リリースのため）。
18. **Applicationの`release.configRef`はConfigを名前で参照する**（2026-12-09、決定17の延長）。APIの`config_ref`は`<config名>-<番号>`のリビジョン名で、番号は環境ごとに決まるため、マニフェストに書くと環境をまたいで使い回せない。マニフェストでは**同じEnvironmentのConfigの名前**を書き、`apply`はそのConfigの最新リビジョンに解決してからReleaseを比べて作る。依存の辺はApplicationの後ろでなく、Configの後ろに引く（Configが先に書かれるため、Releaseは新しいリビジョンを使う）。`plan`は、同じマニフェストでConfigが変わる場合は、リビジョンが未作成でもReleaseの変更として示す。存在しないConfigを名前で指すとエラーにする（Releaseの調整がリビジョン不在で`Failed`になるのを待たない）。特定のリビジョンへの固定は、CLIの`releases create --config-ref`で行い、マニフェストでは扱わない。サーバーとprotoは変えない。Jobの`config_ref`は今回は変えない（必要になれば同じ方式にそろえる）。

## Alternatives Considered

### Alternative 1: サーバー側に望ましい状態を保存し、収束させる
- **Pros**: ドリフトの検知、GitOps
- **Cons**: 新しいサービスが要り、認可と監査が二重になる。状態管理が重い
- **Why not**: 省リソース優先の方針に反する。マニフェストのスキーマは流用できるので、後から足せる

### Alternative 2: 最初からTerraform providerまたはPulumiで提供する
- **Pros**: 既存のIaC運用に載る
- **Cons**: providerの保守が重く、具体的な要求が無い
- **Why not**: `apply`の前提が揃えば後から作れる。まずは`apply`だけで足りる

### Alternative 3: マニフェストにクライアント指定のUUIDを書く
- **Pros**: 名前の一意性チェックと競合の処理が不要で、新しい`name`フィールドも要らない
- **Cons**: 手書きもAI生成も不自然で、再生成のたびに別リソースになる。同じマニフェストを複数の環境に使い回せない。参照が読めない。既存リソースの取り込みができない
- **Why not**: 主な用途がAI生成と環境間の再利用なので、人間可読な名前のほうが合う。主要なクラウドも、利用者が決めた名前を同一性にしている

### Alternative 4: `slug`と`name`を分けたままにする
- **Pros**: ホスト名を同一性と無関係に変えられる
- **Cons**: マニフェストに同じ値が並び、WORKERだけ名前の扱いが非対称になる
- **Why not**: 名前もslugも作成後は変更不可なので、統合しても失うものがない。必要になれば任意項目を足せる

### Alternative 5: 「省略なら維持」または「全置換」のUpdateを残す
- **Pros**: 既存のまま。全置換は単純
- **Cons**: 前者は値を消せない。後者は部分更新が`Get`→書き換え→`Update`になり競合しやすい
- **Why not**: `FieldMask`は部分更新と宣言的更新の両方を表せる

## Consequences

### Positive
- 状態ファイルもサーバー側の状態も増えず、省リソース方針に沿う
- AIが生成した構成を、`plan`で機械的に検証できる
- 名前、`FieldMask`、変更不可の印、`etag`は、将来のTerraform／Pulumi対応にも流用できる
- 値を消せない問題と、Updateの意味の不揃いが解消する

### Negative
- Application、Function、Database、Job、Topic、Subscriptionのproto、サービス、SDK、CLI、Console、MCP、e2e、docsに広く波及する（`name`導入で約40〜50ファイル、さらに`FieldMask`化）。別リポジトリ`minerva-samples`も直す
- Application／Functionの`name`は共有の名前空間で、WORKERの名前もホスト名の候補を塞ぐ
- Kubernetes保存のリソースは、`LostSlugRace`方式のため、名前の一意性が最終的に整合する程度の強さにとどまる
- `prune`は印（`labels`）を持つリソースだけが対象（決定16）。印の無い既存リソースは`--adopt`で取り込むまで、マニフェストから消しても自動では削除されない

### Risks
- **変更不可の見落とし**: 機械可読な印を付け忘れたフィールドは、置換の警告が出ない。サービス側の拒否（`FAILED_PRECONDITION`）を最後の砦にする
- **置換の事故**: データを持つリソースの置換。既定で拒否し、再入力を求めて緩和する
- **MCPツールの複雑化**: ネストしたリソースとmaskは、LLMが組み立てるには複雑。ツールの説明で補う
- **JetStreamが期待どおり更新できない場合**: TopicとSubscriptionのUpdateを見送り、変更不可に倒す

## 未決事項

- ~~Projectの名前を一意にするか~~ 解決（2026-11-01）: Organization内で一意にする。`projects`に`UNIQUE (organization_id, name) WHERE state <> 'DELETED'`の部分一意インデックスを足した（`db/project/migrations/000005`）。名前は`DELETED`になるまで確保され、`DELETE_REQUESTED`・`DELETING`の間は再利用できない。`DELETED`で解放される。重複は`ErrNameTaken`（`AlreadyExists`）。これで`metadata.project`は名前だけで解決でき、`List`が複数件を返す曖昧さは起きない
- ~~NATS JetStreamの更新可否~~ 解決（Phase 0 S1）: 上限値と`ack_wait`／`max_deliver`は更新可、`start_from`（`deliver_policy`）は更新不可。決定7どおりTopic／Subscriptionの`Update`を足す
- ~~`LostSlugRace`の強さ~~ 解決（Phase 0 S3、Phase 4）: 事後判定では足りないと実測で分かり、決定的な名前の予約オブジェクト（Lease、`pkg/namereserve`）に切り替えた（決定8）
- ~~依存の待ちの既定値（60秒）~~ 解決（Phase 0 S13）: 待ちが要る辺はTopic→Subscriptionのみ（Topic ACTIVEまで0.8〜6.8秒、Subscription ACTIVEまで0.6〜5.8秒）。60秒で足りる。Environment→Applicationと→CustomDomainは待ち不要で、CustomDomainの`ACTIVE`はDNS次第のため`pending`で報告する。Serviceの有効化（`project services enable`）も依存の辺としてマニフェストで扱う
- クォータの読み取りRPCが無く、`plan`でのクォータ超過検出は見送る（Phase 0 S12）
- ~~マニフェストの`release`で外部イメージを表せるか~~ 解決（Phase 0 S11 再調査）: `TriggerBuild`の`BuildSource.existing_image`がビルドを飛ばしてBuildを作り、`build_reconciler`が許可リスト（`ImageRegistryNotAllowed`）とダイジェスト固定（ADR-0088）を適用する。よって外部イメージは「`existing_image`のBuild → `CreateRelease(build_id)`」で表せる。`apply`は`release.image`を、同じ参照・ダイジェストのBuildが既にあれば再利用し、無ければ`TriggerBuild`して成功を待つ（待ちはBuild完了までで、決定14の上限の対象に加える）
- ネストしたリソース＋maskのMCPツールの形
- ~~`prune`と、管理対象の印（`labels`）を入れるか~~ 解決（2026-11-23）: 予約キー`paas.dev/managed-by`だけを持つ`labels`を入れ、`--adopt`で明示的に採用し、`--prune`は印のあるものだけを消す（決定16）。実装・Kind実機確認とも完了（2026-11-23）。マニフェストが触れないProjectは走査しない
- 第2段階の`manifest`サービスを別ADRにする際の前提:
  - 状態（DB、実行履歴）を持たない。履歴は監査ログに任せる
  - 利用者本人のトークンを転送するだけにする。サービス自身の身元で他サービスを呼ばない（confused deputyの防止）
  - 独自の権限を持たない。認可は各サービスの既存RPCに委ねる
  - 待ちは依存の辺ごとの短い上限のみ（決定14）。全体の完了は待たない。待つとアクセストークンの有効期限を超えて途中で失敗する
  - 途中で失敗しても巻き戻さず、再実行で収束させる
  - ~~独自の権限が無いサービスを、IAMのカタログ登録（ADR-0029／0075）に載せる必要があるか~~ 解決（2026-12-22、[ADR-0179](0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)）: Projectごとの有効化の対象とするので、`ServiceOperatorService`で登録する。有効化の判定のため、入口の権限`manifest.apply`を持つ
- `release`項目の詳細（イメージとBuildの関係、`config_ref`の解決、ロールアウト戦略の既定、`auto_build`との排他）
- `plan`にクォータの検証を含められるか（読み取りAPIの有無）
- `plan`での書き込み権限の事前確認、削除（`minerva delete -f`）、CLIの構成（`minerva plan`／`apply`を最上位に置く）、マニフェストの`apiVersion`と`kind`の命名は、各Phaseで決める
- ~~既存リソースのエクスポート（`minerva export`）~~ **（実装済み 2026-11-23: [cli-sdk-design.md](../design/cli-sdk-design.md) 6.4）**
- `apply`1回を束ねる相関ID（監査）を入れるか

## Related

[ADR-0003](0003-crd-based-state-management.md)、[ADR-0035](0035-mcp-tools-generated-from-proto-via-runtime-reflection.md)、[ADR-0128](0128-ai-credentials-byok-in-dedicated-ai-service.md)、[cli-sdk-design.md](../design/cli-sdk-design.md)、[ai-service-design.md](../design/ai-service-design.md)、[declarative-apply-implementation-todo.md](../todo/declarative-apply-implementation-todo.md)
