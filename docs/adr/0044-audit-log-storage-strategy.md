# ADR-0044: 監査ログの永続化はClickHouse（ホット層）+テナント所有オブジェクトストレージ（アーカイブ層）の2層とし、スケーラビリティを最優先する

**Date**: 2026-09-16（2026-09-21改訂）
**Status**: accepted
**Deciders**: lon9, Claude

## Context

[control-plane-architecture.md](../architecture/control-plane-architecture.md) 5章は、データストア戦略として「CRDを正とする」方針（Option B）を採用しつつ、CRDに向かないものは別ストアを持つとした上で、監査ログについてのみ「大量の監査ログ → 別途ログ基盤（Loki等）」（180行目）と一行で触れているだけで、具体的な決定はしていない。同10章の未確定事項リストにも「監査ログ基盤」自体は明示的に挙がっていないが、隣接する論点として「プラットフォームがユーザー所有の外部リソース（例: 監査ログアーカイブをユーザー自身のオブジェクトストレージへ保存する場合など）へアクセスするための外部認証情報の保管・利用方式」（234行目）が未確定事項として残っている。

一方[ADR-0025](0025-trusted-system-service-role-binding-registry.md)は、Audit Log Serviceが「テナントごとのプロジェクトが持つオブジェクトストレージへ監査ログをアーカイブする」ことを前提に、そのための自己RoleBinding付与の仕組み（`CreateTrustedRoleBinding` + `audit.archive.write`）まで既に決定済みである。「テナント所有オブジェクトストレージへのアーカイブ」という着地点はADR-0025の時点で暗黙の前提になっている。

### 改訂の経緯

初版（2026-09-16）はホット層にPostgresを採用し、ClickHouseは「量が増えた場合の第2段階の移行先」としていた。根拠は、監査ログの想定量が低いこと、新規コンポーネントを増やさないこと、プロジェクトの技術選定基準（省リソース優先、2026-09-09）だった。

2026-09-21、**スケーラビリティを最優先とする**旨の指示があった。これにより次の理由で判断が逆転する。

- 初版がPostgresを選んだ理由は、量が小さい可能性・小規模な自前運用・移行の安さ・省リソースだった。スケーラビリティを最優先にすると、これらはいずれも決め手にならない
- 将来ClickHouseへ移す前提なら、Postgres向けの実装（`ON CONFLICT DO NOTHING`、Postgresのパーティション設計、ロール分離）は作って捨てることになる
- 初版が課していた「移植性のための制約」（JOIN・複数文トランザクション・行`DELETE`に依存しない）は、Postgresの強みを使わない縛りだった。ClickHouseでは同じ制約が自然な設計になる

### 決定根拠の訂正（2026-09-21、レビュー指摘による）

上記の改訂を書いた直後に、[audit-log-design.md](../design/audit-log-design.md) 7章で想定イベント量が確定した（平均約25件/s、**Phase 1の想定ピークは500件/s以下**。1万件/sはPhase 2の**ベンチマーク目標**であって想定流量ではない）。

**この量では、書き込みスループットはPostgresでも全く問題にならない。** したがって「書き込みが単一プライマリに集中する」「水平スケールの上限が先に来る」という改訂理由だけでは、この決定を支えられない。ClickHouseを選ぶ根拠は、実際には次の3点であり、これらは想定量でも明確に成り立つ。本ADRのDecisionは、以下を一次の根拠として読むこと。

1. **保持容量と圧縮**: 平均25件/s・1KB/行なら1日約216万行、`retention_class=90d`で**約2億行・約200GB**。ClickHouseの列指向＋圧縮で実効サイズは1桁小さくなる。Postgresでこの規模を保持すると、ホット層のディスクとバキューム・インデックス保守の負担が重い
2. **期限切れ処理が定額**: `DROP PARTITION`はデータ量に依存しない。Postgresのパーティションdropでも同じことはできるが、`(retention_class, toYYYYMM(occurred_at))`の二次元パーティションと、Projectごとに異なる保持クラスの共存はClickHouseの方が素直
3. **構造化フィルタの列指向スキャン**: `ListAuditEvents`の`actor_id`/`action`/`resource_type`/`outcome`による絞り込みは、`project_id`＋期間で範囲を絞った後の列スキャンになる。行指向＋個別インデックスより、追加インデックスなしで済む範囲が広い（[audit-log-design.md](../design/audit-log-design.md) 4.1節）

書き込みのスケール余地（writerレプリカ数、シャード追加）は、この決定の**結果として得られる利点**であって、決定の理由ではない。

判断材料:

- 監査ログはテナント単位のクエリ（「このProjectで誰が何をしたか」を`project_id`と期間で絞り込む）が主用途であり、全文検索や運用者によるログライン横断検索とは性質が異なる
- 構造化フィールド（actor/action/resource/outcome等）ごとの絞り込みと、`page_token`による安定したページネーションが必要
- ADR-0025が既に「テナント所有オブジェクトストレージへのアーカイブ」という長期保持先を前提にしているため、これと矛盾しない設計が望ましい
- 記録の配送経路は[ADR-0048](0048-audit-log-ingest-without-broker.md)（ブローカーなし、gRPC ingest。ADR-0047のKafkaを置き換え）で別に決める。本ADRはストレージ戦略のみを扱う

## Decision

監査ログの永続化は**2層構成**とし、ホット層の主ストアは**ClickHouse**とする。Lokiのようなログ集約基盤は主ストアとして採用しない。

1. **ホット層（クエリ対象）**: ClickHouseの`ReplicatedReplacingMergeTree`に構造化テーブルとして保持する。テナントの`ListAuditEvents`はここに対してクエリする。
   - ソートキーは`(project_id, occurred_at, id)`。テナント別の構造化クエリとkeysetページネーションの主経路になる
   - パーティションは`(retention_class, toYYYYMM(occurred_at))`。保持クラスごと・月ごとに`DROP PARTITION`で期限切れ処理ができるようにする（行`DELETE`やmutationに依存しない）
   - `{shard}`/`{replica}`マクロを使う`Replicated`系エンジンで最初から作る。単一シャード・2レプリカで始めても、シャード追加時にテーブルを作り直さずに済む
2. **冪等性は3層で担保する**（ClickHouseに`ON CONFLICT DO NOTHING`相当はなく、結果整合になる）。
   - (a) writerは、バッチ内のイベントIDから決定的に導出した`insert_deduplication_token`を付けて書き込む（挿入ブロックの重複排除）。writer内のClickHouse挿入の再試行にのみ効き、送信元の再送が別のバッチに入る場合は効かない（(b)(c)が吸収する）
   - (b) `ReplacingMergeTree`が、マージ時に同一ソートキーの行を1行にする
   - (c) 読み取りクエリは`LIMIT 1 BY id`で重複を除く。ソートキーが`(project_id, occurred_at, id)`なので、重複行は隣接し、`FINAL`より安価
   - 再配信は元のイベントと同じ`occurred_at`・`id`を持つので、(b)(c)が効く。ただし`retention_class`が再配信の間にProjectのポリシー変更で変わると別パーティションに入り、(b)は効かない。(c)が最終的な保証になる
3. **メタデータはPostgresに残す**: `audit_retention_policies`と`audit_archive_runs`は、小さくトランザクション（Upsert、状態遷移）を必要とするため、Audit Log Service自身の専用Postgres（`db/audit`）に置く。イベント本体（大量・追記のみ）のみClickHouseに置く
4. **アーカイブ層（長期保持）**: ADR-0025が前提としている「テナント所有オブジェクトストレージへの書き込み」を、監査ログの唯一の長期保持先とする。Audit Log Serviceが定期ジョブでホット層のレコードをバッチ化し、各Projectが設定した外部オブジェクトストレージ（S3互換）へNDJSON等の形式でエクスポートする。ClickHouseの`s3()`テーブル関数は使わない（テナントの認証情報をClickHouseに渡さないため。エクスポートはGoサービスが行う）
5. **アーカイブのwatermarkは`recorded_at`（writerの受理時刻）で取り、安全マージンを引く**: 複数のwriterレプリカが並行して書くため、`recorded_at`が早いバッチが遅れてコミットされうる。watermarkは「現在時刻 − マージン（暫定10分）」を上限とする。送信元が主張する`occurred_at`は遅延到着があるため、watermarkには使わない
6. **期限切れ削除はパーティションdrop**: プルーニングジョブが、対象パーティション内のすべてのアーカイブ有効Projectについて、成功したアーカイブrunのwatermarkがパーティションの上限を超えていることを確認してから`DROP PARTITION`する。1つのProjectのアーカイブが滞ると、そのパーティションのdropが保留される（ストレージが増えるだけで、データは失われない。fail-safe）。滞留はアラートにする
7. **Lokiを含むログ集約基盤は監査ログの永続化には使わない**。[observability-design.md](../design/observability-design.md)が将来課題としているOTelログの送信先候補は本ADRの対象外。両者の区別は[audit-log-design.md](../design/audit-log-design.md) 1章で明記する
8. アーカイブ先の外部オブジェクトストレージへアクセスするための認証情報の保管方式（control-plane-architecture.md 234行目の未確定事項）は本ADRのスコープ外とし、別途決定する。アーカイブ機能のPhaseをブロックする

## Alternatives Considered

### Alternative 1: Lokiを監査ログの主ストアとして採用する
- **Pros**: 大量ログの水平スケール書き込みに強い。control-plane-architecture.md 180行目が名指ししている候補そのもの
- **Cons**: LogQLはラベル+全文検索が主軸で、`project_id`+期間+actor+action等の構造化フィルタと厳密なページネーションには不向き。ADR-0025が前提にしているアーカイブとは別に、もう1つの永続化先を運用することになる
- **Why not**: 監査ログの主用途（テナント向けの構造化クエリ）にLokiは最適化されていない。加えてLokiのライセンスはAGPLv3で、本プロジェクトの「非コピーレフトのOSSライセンスで公開する」方針（2026-09-21確認）と相容れない（ライセンスは記憶に基づく記述であり、採用を再検討する場合は必ず一次情報で確認する）

### Alternative 2: ホット層を持たず、常にテナント所有オブジェクトストレージへ直接書き込み、クエリもそこから行う
- **Pros**: Audit Log Serviceが自前のホット層を持たずに済み、構成がシンプルになる
- **Cons**: オブジェクトストレージへの書き込みはADR-0025の自己RoleBinding付与が完了して初めて可能になる。新規Projectの設定前や、対象ストレージが一時的に到達不能な間、書き込みも直近のクエリもできなくなる。任意条件でのページネーション・絞り込みをテナントごとに異なる外部ストレージに対して直接行うのは実装コストが高い
- **Why not**: 可用性とクエリ性能の両面でホット層を持つ方がリスクが小さい

### Alternative 3: ホット層のみとし、アーカイブ層は作らない
- **Pros**: 外部オブジェクトストレージへのアクセス（未確定事項）を先送りできる
- **Cons**: ADR-0025の`CreateTrustedRoleBinding`のユースケース説明が前提にしていた機能そのものが実現されない。年単位の長期保持要件を満たせない
- **Why not**: ADR-0025が既に確定させた設計判断と矛盾する。アーカイブ機能の実装着手は外部クレデンシャル管理方式の決定を待って良いが、ストレージ戦略としては最初から2層で設計しておく

### Alternative 4: VictoriaLogsをホット層の主ストアとして採用する
- **Pros**: 省リソースで圧縮率が高く、高カーディナリティなフィールド検索に強い
- **Cons**（公式ドキュメントとGitHub issueで確認した内容）:
  - 取り込み時・読み取り時のいずれにも重複排除がない（要望issueは[VictoriaLogs#18](https://github.com/VictoriaMetrics/VictoriaLogs/issues/18)でopen）。at-least-onceで再配信されたイベントは重複して保存され、クエリでも二重にカウントされる
  - 取り込んだログはまずメモリバッファに置かれ、ディスクへの保存は`-inmemoryDataFlushInterval`（デフォルト5秒）ごと。200応答が永続化後であることを示す記述は見つからなかった（ackと永続化のタイミングは未実測）
  - 保持期間はインスタンス全体の`-retentionPeriod`のみで、Project単位の`hot_retention_days`を実現できない
  - 削除APIはv1.51.0で追加されたが、全ログを書き換える処理で、GDPR等の例外的な用途向けで頻繁な削除は非推奨とされている
  - `(AccountID, ProjectID)`はuint32のペアで、UUIDの`project_id`を直接対応させられない
  - 単一ノードに組み込みのレプリケーションはなく、コレクタ側での複数台への二重書きが前提
- **Why not**: Project単位のretention、冪等性、削除運用、テナント分離のいずれもClickHouseの方が素直に実現できる。VictoriaLogsは運用ログ（OTel Logs）の保存先候補としてObservability側で評価するのが筋

### Alternative 5: Postgres（時間パーティション）をホット層とし、量が増えたらClickHouseへ移す（初版の決定）
- **Pros**: 新規の運用コンポーネントが不要。ULIDの`ON CONFLICT DO NOTHING`で厳密な冪等insertができる。小規模な自前運用に向く。ホット層の保持期間が90日でアーカイブが長期保持を担うため、後の移行コストは小さい
- **Cons**: 90日保持で約2億行・約200GBになり、行指向ではディスクとバキューム・インデックス保守の負担が重い。`ListAuditEvents`の多条件フィルタには追加インデックスが要る。ClickHouseへ移す前提なら、Postgres向けの実装（冪等insert、パーティション設計、ロール分離）を作って捨てることになる
- **Why not**: 2026-09-21にスケーラビリティ最優先の指示があったため。ただし**書き込みスループットは却下理由ではない**（想定ピーク500件/sはPostgresで十分に捌ける。「決定根拠の訂正」参照）。決め手は保持容量・圧縮・パーティションdrop・列指向フィルタの4点。省リソースと小規模運用の簡便さは、この決定で明示的に手放すもの（Consequences参照）

### Alternative 6: TimescaleDBをホット層に使う
- **Pros**: Postgresのまま、チャンク単位のdropで期限切れ処理が安価になる
- **Cons**: 圧縮などの主要機能はTimescale License（ソース公開型でOSSではない）配下で、非コピーレフトOSSの方針と合わない。水平スケールはPostgresの延長で、ClickHouseほど伸びない
- **Why not**: 方針に合わず、スケーラビリティ上の利点もClickHouseに劣る

### Alternative 7: ClickHouseのKafkaエンジン（またはKafka Connect等のシンク）で、Kafkaから直接ClickHouseへ取り込む
- **注記（2026-09-21）**: 本案はADR-0047（Kafka採用）を前提としていた。[ADR-0048](0048-audit-log-ingest-without-broker.md)でKafkaを使わなくなったため、現在は該当しない。将来ブローカーを追加する場合の検討材料として残す。
- **Pros**: writerサービスを書かずに済む。取り込みの並列度がKafkaのパーティション数に自然に従う
- **Cons**: 送信元の詐称の検証（`source_service`とtopicの一致、許可`action`プレフィックス、[audit-log-design.md](../design/audit-log-design.md) 3.1節）を挟む場所がない。バッチ境界とdedup tokenをこちらで制御できない。取り込み失敗時の再試行・`Term`相当の扱いも制御しにくい
- **Why not**: 監査ログは受け入れ時の検証が要件であり、writerサービスが必要。ClickHouse側の取り込みは書き込みバッチの制御が要るため、Goのwriterから行う

## Scale Path

量は未計測であり、以下は拡張の道筋の枠組みであって、**具体的な閾値は未確定（Phase 2のベンチマークで確定する）**。

| 段階 | 構成 | 拡張の操作 |
|---|---|---|
| 初期 | ClickHouse: 1シャード×2レプリカ+Keeper3台。audit-writer: 複数レプリカ（ブローカーなし、ADR-0048） | — |
| 拡張1 | 同上 | writerレプリカ追加（Audit Log Service自体はステートレスにスケール）、ClickHouseの垂直拡張。流入が10万イベント/s級になる、または複数の購読者が必要になった場合は、writerの手前にKafkaを追加する（ADR-0048の見直しの条件） |
| 拡張2 | ClickHouse: シャード追加（Distributedテーブル） | S3バックエンドのストレージポリシーでコールド層を作り、ホット層の保持期間を実質的に延ばす |
| 拡張3 | プラットフォーム側にIceberg/Parquetのレイクを持つ | テナントバケットは署名付きマニフェスト付きのエクスポート（コピー）になる |

- **シャーディングキー**は、最初のシャード追加時に決める。`project_id`でシャーディングするとテナントのクエリが1シャードで済むが、巨大テナントが偏る。`id`（ULID）でシャーディングすると均一に散るが、テナントのクエリが全シャードにファンアウトする。既定案は`cityHash64(project_id)`とし、巨大テナントの偏りが実測で問題になった場合にsaltの追加を検討する（未確定事項として[audit-log-design.md](../design/audit-log-design.md) 7章で追跡）
- 拡張3でプラットフォーム側にレイクを持つ場合、テナントバケットが「唯一の長期保持先」ではなくなり、[ADR-0025](0025-trusted-system-service-role-binding-registry.md)の前提が変わる。その時点で別ADRで扱う

### 実装から守る制約
1. `AuditStore`（repo層）のインターフェースは、**バッチ書き込み**（バッチ冪等トークンを受け取る）と`(project_id, occurred_at, id)`の**keysetページネーション**に絞る。JOINや複数文トランザクションに依存させない（ClickHouseで自然に書けない操作を持ち込まない）
2. イベントIDはULIDとし、発行元で採番する
3. `retention_class`（例: 30日/90日/1年）を列として最初から持つ。パーティションキーの一部であり、Projectの設定変更は新規データにのみ効かせる
4. バッチの冪等トークンは、バッチ内のイベントIDから決定的に導出する
5. ホット層の期限切れ削除は、パーティションdrop（行`DELETE`・mutationに依存しない）
6. 将来ブローカーを追加した場合も、パーティションキーに`project_id`を使わない（巨大テナントの偏りを避ける。監査ログに厳密な順序保証は不要で、クエリ時に`occurred_at`とULIDで並べる）
7. `occurred_at`は送信元が主張する値でありながらパーティションキー（＝保持期限の起点）でもあるため、**writerが許容窓を検証する**（過去7日・未来5分、[audit-log-design.md](../design/audit-log-design.md) 4.1節。2026-09-21追加）。過去側の窓は最短の`retention_class`（30日）より十分短くし、受理されたイベントが期限切れのパーティションへ着地しないことを保証する。パーティションキーを`recorded_at`にしない理由は、再送のたびに値が変わり、月境界をまたいだ再送で冪等性の層(b)が効かなくなるため

## Tamper Resistance: Threat Model and Limits

監査ログには「改ざんされていないこと」への期待があるが、**プラットフォーム運用者（DBと署名鍵の双方に触れる主体）は、自前DB内のハッシュチェーンだけでは防げない**（全行を再計算して書き換えられる）。改ざん検知が意味を持つのは、検証の起点（アンカー）が改ざん者の権限の外にある場合に限られる。この認識に基づき、防ぐ対象と防げない対象を次のように区別する。

本節が扱うのは**保存後の改ざん**であり、**保存前の偽造**（偽イベントのingest）は別の脅威である。両方を1つの表に並べる。

| 脅威 | ホット層のDBユーザー分離 | アーカイブ層（テナントバケット + バージョニング + 署名付きマニフェスト） |
|---|---|---|
| 侵害されたAudit Log Serviceのクエリ経路、アプリのバグによる誤更新 | 防げる | 該当なし |
| プラットフォーム運用者（DB全権限 + 署名鍵） | **防げない** | エクスポート済みの過去分は防げる（バージョニングと署名付きマニフェストの範囲内）。未エクスポートの分は防げない |
| テナントが運用者を信頼できない場合の検証 | 手段なし | テナントが自分のバケットの内容だけで連続性を検証できる |
| **ingest経路での偽イベントの注入**（保存前の偽造） | **該当なし（防げない）** | **該当なし（防げない）**。偽イベントは「正しく保存された本物」としてアーカイブされ、署名付きマニフェストはむしろそれを保証してしまう |

**ingest経路での偽造について**（2026-09-21追記、レビュー指摘による）: ingestの認証はbearer token（[ADR-0050](0050-audit-log-ingest-authn-authz.md)）だが、トークンは既存の全サービス間通信と同じく**平文gRPC**を流れる。経路上でトークンを取得できる相手は、任意の`project_id`・`actor_id`・`action`のイベントを注入できる。本節の仕組み（DBユーザー分離、Object Lock、マニフェストのチェーン）は、**いずれもこの脅威に効かない**。監査証跡では、偽の証跡が「正」として残り事後に本物と区別できないため、他のRPCが同じ問題を持つこと以上の重みがある。緩和は、ingestエンドポイントを外部に公開しないこととNetworkPolicy、および`source_service`による事後の絞り込みにとどまる。根本的な解消はプラットフォーム全体のTLS化（メッシュ決定）を待つ（[audit-log-design.md](../design/audit-log-design.md) 3.1節「残存リスク」）。

### 方針（すべてproposed）
1. **ホット層**: ランタイム用のClickHouseユーザーには`audit_events`への`INSERT`/`SELECT`のみを付与し、`ALTER UPDATE`・`ALTER DELETE`・`ALTER DROP PARTITION`は付与しない。パーティションdropはプルーニング専用ユーザー（別コネクション）にのみ付与する。**マイグレーションはランタイムとは別のユーザーで実行する**（DDLの権限をランタイムに持たせない）。ClickHouseは`UPDATE`/`DELETE`をmutation（`ALTER`系）として扱う。**検証結果（2026-09-21、ClickHouse 25.8）**: `ALTER TABLE ... DROP PARTITION`に要る権限は`ALTER DELETE`そのもので、これより細かい権限はない。したがって、パーティションdropだけを許す`GRANT`は作れず、プルーニング用ユーザーは`ALTER DELETE`を持つ結果、`ALTER TABLE ... DELETE WHERE ...`で個別の行も消せる（`UPDATE`・`INSERT`・`SELECT`・`TRUNCATE`・テーブルのdrop・lightweight `DELETE FROM`は拒否される。db/auditchのテストで確認済み）。プルーニング用ユーザーはパーティション一覧のため`system.parts`の`SELECT`も持つ（2026-10-08。`audit_events`の`SELECT`は拒否のまま）。この差を**受け入れる**（2026-09-21決定）。理由: 行単位の削除ができるのはプルーニング専用の資格情報だけで、writer・adminは持たず、ランタイム・マイグレーションの各ユーザーは削除系をすべて拒否される。代替案（ClickHouse外の追加統制、TTLへの委譲）は、複雑さに見合う効果がないか、アーカイブ確認後にdropする要件と両立しない。次の「明示的な限界」に反映する
2. **アーカイブ層**: Audit Log Serviceがテナントバケットに対して持つ権限は書き込み（ストレージサービスの書き込み専用ロール、[ADR-0051](0051-audit-archive-uses-storage-write-role-not-dedicated-permission.md)）のみとし、削除・上書きの権限は持たない。バケットの上書き防止は[ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)に従いバージョニングで担い、Object Lockは導入しない（2026-10-08、lon9決定。SeaweedFSでの併用に既知の不具合があるため）。アーカイブ有効化時にバケットのバージョニング状態を確認し、無効なら警告する（強制はしない）
3. **署名付きマニフェスト**: 各エクスポートバッチに、対象オブジェクトのSHA-256、件数、`watermark`、**直前のマニフェストのハッシュ**、署名を含むマニフェストを添えて同じバケットに書く。テナントはマニフェストのチェーンで、欠落・差し替え・順序入れ替えを検出できる。Merkle木は今は導入しない（YAGNI。単一バッチが巨大になった場合に再検討）
4. **署名鍵の保管**: 鍵をどこに置くかは、control-plane-architecture.md 234行目の未確定事項（外部クレデンシャルの保管方式）と同じ問題であり、[audit-log-design.md](../design/audit-log-design.md) 7章で追跡する。**鍵を持つ運用者は、将来のバッチのマニフェストを偽造できる**（過去にエクスポート済みでObject Lock下にある分の書き換えはできない）

### 明示的な限界
- 保持期間内かつ未エクスポートのレコードは、運用者がDBを直接書き換えれば検出できない。これを「監査証跡が運用者に対して改ざん不可能」と説明してはならない。テナント向けドキュメントには「エクスポート後の分について、テナントが自分のバケットで検証できる」と限定して書く
- **プルーニング用の資格情報は、パーティションdropだけでなく行単位の削除もできる**（上記方針1の検証結果）。この資格情報を奪われた、または持つ運用者・ジョブは、保持期間内の未エクスポートの行を個別に消せる。緩和は、資格情報をプルーニングのCronJobだけが持ち、writer・adminには渡さないことに限られる。「プルーニング用ユーザーはパーティションdropのみ」と説明してはならない
- プルーニング用ユーザーも同一プロセス内の別プールとして持つ場合、コード実行を奪われた攻撃者には無力である。防げるのはクエリ経路経由の攻撃までである。プルーニングを別プロセス（CronJob）に分ける案は、必要になった時点で検討する

## Consequences

### Positive
- 書き込みはwriterレプリカ数で、ホット層はClickHouseのシャード数で、それぞれ水平にスケールできる。単一プライマリに書き込みが集中する構成にならない
- テナント向けクエリ（`ListAuditEvents`）は`(project_id, occurred_at, id)`のソートキーに素直に乗り、keysetページネーションで安定した順序を返せる
- パーティションdropによる期限切れ処理は、データ量に依存せず安価
- ADR-0025が確定させた「テナント所有オブジェクトストレージへのアーカイブ」という着地点と矛盾しない
- 初版で「第2段階の移行先」としていたClickHouseへの移行作業と、それに伴うPostgres向け実装の作り直しが不要になる

### Negative
- **運用コンポーネントが増える**: ClickHouse（+Keeper）が新規に加わる（Kafkaは使わない、[ADR-0048](0048-audit-log-ingest-without-broker.md)）。プロジェクトの技術選定基準「省リソース優先」（2026-09-09）とは、スケーラビリティを優先することで明示的にトレードオフする。小規模な自前運用者にとっての導入障壁が上がる。ただし、小規模・ローカルはClickHouse 1コンテナ+サーバー内蔵Keeperで動かせ、DDLは本番と同じ（2026-09-21決定、[audit-log-design.md](../design/audit-log-design.md) 7章）。単一ノードでもReplicatedテーブルにはKeeperが必要で、この構成は冗長性を持たない
- **冪等性が結果整合になる**: 重複行が一時的に存在し、読み取り側（`LIMIT 1 BY id`）で吸収する。`ListAuditEvents`のクエリ実装がClickHouse固有の作法に依存する
- **メタデータ（Postgres）とイベント（ClickHouse）の2ストア構成**になり、アーカイブrunの成否とプルーニングの整合は、別ストア間の補償的な順序（成功確認後にdrop）で担保する
- マイグレーションとランタイムでユーザーを分離する必要があり（改ざん耐性の節）、他サービスの構成と揃わない
- テナントがアーカイブ先を設定していない間は、ホット層の`retention_class`の期間を過ぎたレコードを未エクスポートのまま削除する（2026-09-21決定、[audit-log-design.md](../design/audit-log-design.md) 4.3節）。長期保持にはアーカイブの有効化が必要になる
- ClickHouseは`sync`挿入でもレプリカ間の可視性に遅れがありうる。`ListAuditEvents`は数秒の遅延を許容する仕様になる

### Risks
- **ベンチマークで確認するまで確定できない前提が残る**（下記「実装着手前の検証項目」で機構そのものは検証済み。負荷下の挙動は未確認）。特に冪等性の3層構成が、実際のバッチ再試行・writer再起動・マージ遅延の下で重複を許容範囲に収められるかは、ベンチマークで確認するまで確定できない
- ホット層の保持期間中にClickHouseが障害を起こした場合、レプリカがなければ未アーカイブ分が失われうる。`ReplicatedMergeTree`+`insert_quorum`で緩和するが、設定の可否・性能への影響は未検証
- 外部オブジェクトストレージへのアクセス認証情報の保管方式が未決のため、アーカイブ層は本ADR単体では実装着手できない。ホット層のみ先行実装する2段階計画になる

### 実装着手前の検証項目（2026-09-21に検証。ClickHouse 25.8、単一ノード+内蔵Keeper。`db/auditch/semantics_test.go`が実挙動を固定している）
- ✅ **`insert_deduplication_token`**: 同じtokenで同じバッチを2回書くと1回分しか入らない（Replicatedテーブルの挿入ブロック重複排除）。**tokenは内容ではなくtokenそのもので判定される**: 同じtokenで**別の**バッチを書くと、2つ目は**エラーなしで捨てられる**（`TestSameDedupTokenDropsADifferentBatch...`）。writerがtokenをバッチ内のイベントIDから決定的に導出すること（ADR-0048）は、冪等性の要件であると同時に、欠落を防ぐ要件でもある。tokenを再利用・固定値にしてはならない
- ✅ **`ReplacingMergeTree`と`LIMIT 1 BY id`**: 別のtokenで再送されたイベント（同じ`id`・`occurred_at`）は、挿入時には重複排除されず物理的に2行になるが、`LIMIT 1 BY id`のReadでは1行になり、`OPTIMIZE ... FINAL`（マージ）で物理的にも1行になる。**マージの重複排除はソートキー全体（`project_id, occurred_at, id`）が一致する行にしか効かない**: 同じ`id`で`occurred_at`だけ異なる再送は、マージ後も2行残る。Readの`LIMIT 1 BY id`は`id`だけで重複を除くため、この場合も1行になる。したがって、**writerは再送で`occurred_at`を書き換えてはならず、Readは`id`で重複を除く必要がある**（3層の冪等性のうち、Read層が最後の砦になる）。`LIMIT 1 BY`のコスト（p50/p99）はPhase 2のベンチマークで測る
- ✅ **`insert_quorum`**（単一ノードで確認）: `insert_quorum=1`では挿入でき、レプリカ数を超える`insert_quorum=2`は`TOO_FEW_LIVE_REPLICAS`（285）で失敗し、行は入らない。**未検証（2レプリカが要る）**: `select_sequential_consistency`が必要になる条件。クォーラム書き込み直後に別のレプリカから読むと最新の行が見えないことがあるが、設計書5章は「書き込み直後の数秒は反映されないことがある」を許容しており、`List`は`select_sequential_consistency`を要求しない前提とする。2レプリカ構成のHelm展開（Phase 8）で実測する
- ✅ `GRANT`が`ALTER UPDATE`/`ALTER DELETE`/`ALTER DROP PARTITION`を個別に制御できること: **検証済み（2026-09-21）**: `ALTER DROP PARTITION`という独立した権限はなく、`ALTER DELETE`で表される。`ALTER UPDATE`と`ALTER DELETE`は個別に制御できる。結論と受け入れの判断は方針1
- ✅ **ライセンス**: ClickHouse本体はApache-2.0（GitHubのライセンス判定と、`clickhouse/clickhouse-server:25.8`のイメージ内バージョン25.8.33.6の公式ビルドで確認）。採用するGoクライアント`clickhouse-go/v2`（v2.48.0）もApache License 2.0（モジュールの`LICENSE`を確認）

### イメージ更新の追記（2026-09-22、`clickhouse/clickhouse-server:26.9`へ更新）

- docker-compose.yml・`db/auditch/dbtest`のイメージタグを`25.8`から最新安定版`26.9`へ更新した
- **権限モデルの既知のギャップが1つ増えた**: 25.8ではpruning用ユーザー（`ALTER DELETE`のみ許可、上記✅項目参照）に対する`DELETE FROM ... WHERE ...`（lightweight DELETE構文）は`ACCESS_DENIED`だったが、26.9では**成功する**（`db/auditch/clickhouse_test.go`の`TestKnownGapPruneUserCanLightweightDeleteIndividualRows`で固定）。到達可能な権限自体は変わらない——lightweight DELETEは既存の`ALTER DELETE`ベースの既知のギャップ（行単位削除）と同じ行を削除できるだけで、削除できる対象が広がるわけではなく、同じ権限を行使できるSQL構文が増えただけ。他の検証項目（`insert_deduplication_token`・`ReplacingMergeTree`・`insert_quorum`・`GRANT`の粒度）は26.9でも全テストパスを確認済み（2026-09-22時点）

### イメージ更新の追記（2026-09-23、`clickhouse/clickhouse-server:26.9-alpine`へ更新）

- リソース最小化方針（`docker-compose.yml`の他サービスも軽量イメージ優先）に合わせ、同じ`26.9`のまま公式Alpineベースのタグへ切り替えた。バージョンは変えていないため、上記2026-09-22の追記で確認済みの権限モデルの挙動（lightweight DELETEの既知のギャップ含む）に変化はない
- `db/auditch/...`の全テスト（`insert_deduplication_token`・`ReplacingMergeTree`・`insert_quorum`・組み込みKeeperでの`ON CLUSTER`DDL・`ReplicatedMergeTree`を含む）がAlpineタグでも無変更で全てパスすることを確認済み（2026-09-23）

## Related

このADRは[ADR-0025](0025-trusted-system-service-role-binding-registry.md)が前提としていたアーカイブ先ストレージの位置付けを具体化するものであり、supersede関係にはない。

記録の配送経路（ブローカーを置かないgRPC ingest）は[ADR-0048](0048-audit-log-ingest-without-broker.md)で扱う（ADR-0047のKafkaを置き換え）。ストレージ戦略（本ADR）と配送経路（ADR-0048）は独立しているが、writerのバッチ境界と冪等トークンは両者をまたぐ設計になる（[audit-log-design.md](../design/audit-log-design.md) 6章）。
