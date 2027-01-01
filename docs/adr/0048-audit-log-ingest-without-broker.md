# ADR-0048: 監査ログの記録経路にブローカーを置かず、送信元のプロセス内キューからaudit-writerへgRPCで直接送る

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude
**Supersedes**: [ADR-0047](0047-audit-log-ingest-via-kafka.md)

## Context

[ADR-0047](0047-audit-log-ingest-via-kafka.md)（proposed、2026-09-21）は、スケーラビリティを最優先とする前提で、監査ログの配送経路にApache Kafkaを採用した。その後、「Kafkaは重いので、可能なら避けたい」という指示があり、想定量と要件を検討し直した。

- **想定量**: 監査対象は、[audit-log-design.md](../design/audit-log-design.md) 1章・7章のとおり「意味のあるビジネスイベント」（RoleBinding・AccessRequest・Projectの作成/削除など）であり、全リクエストではない。本ADRの起草時は「暫定の設計目標1万イベント/s」を仮置きしていたが、同日中に7章で見積もりが確定したため、次の数字に差し替える（2026-09-21訂正）。
  - **平均約25件/s、Phase 1の想定ピークは500件/s以下**（10万Project×1日20操作、10万User×1日2ログインの仮定）。1イベント1KBなら約0.5MB/s、1日約216万件
  - **1万件/sはPhase 2のベンチマーク目標**であって想定流量ではない。想定に対して約20倍の余裕を確認するための数字
  - この量では、Kafka（ブローカー3台、RF=3）は**桁違いに過剰**である。当初の1万件/sという仮置きでも過剰と判断したが、確定値はさらに2桁小さい。ブローカーが妥当になるのは10万件/s級（50〜100MB/s）になった場合（Decision 10）
- **欠落の許容**: 「1件も欠落しない」ことは必須要件としない（2026-09-21、ユーザー判断）。設計書6章の欠落経路(a)プロセスクラッシュ時のキュー内イベント、(b)キュー溢れによるドロップは許容する。送信元サービスの業務DBに書くtransactional outboxは、この要件では不要と判断した
- **失敗の記録**: `outcome`が`denied`・`error`のイベントも記録したい。これは業務トランザクションとは独立に記録できればよく、outboxの「業務変更と同一トランザクション」という性質は不要である。プロセス内キューの方が、業務がロールバックされた場合の記録にも自然に使える

## Decision

監査ログの記録経路に**ブローカーもoutboxも置かない**。送信元サービスは、共有クライアントライブラリ`pkg/auditlog`のプロセス内キューから、audit-writerが公開するgRPCのingest RPCへ、バッチで直接送る。

```
送信元サービス → pkg/auditlog（バウンデッドキュー、バッチ化）
→ gRPC AuditIngestService.RecordEvents（unaryのバッチ）
→ audit-writer（検証 → 複数リクエストをまとめてバッチ化）
→ ClickHouseへバッチINSERT
→ コミット成功後に、各リクエストへ成功を返す（group commit）
```

1. **ingest RPC**: 内部専用の`AuditIngestService.RecordEvents`（unaryのバッチ）。`cmd/audit-writer`が公開し、外部には公開しない。テナント向けの`AuditService`（`cmd/audit-admin`）とは別のprotoサービスとする。応答は、ClickHouseへのコミット後にのみ成功を返し、イベントごとの結果（受理／検証失敗による拒否）を含む
2. **送信元の認証**: サービス間認証（方式は[ADR-0050](0050-audit-log-ingest-authn-authz.md)で決定: access tokenのローカル検証と、信頼済みシステムサービスclaim）で送信元を識別し、writerは認証されたピアから`source_service`を決めて、ペイロードの`source_service`と照合する。不一致は拒否する。IAM Authzの`CheckPermission`は使わない（記録がIAMの可用性に依存しない）。KafkaのSASL/topic/ACLと、その認証情報の発行・ローテーションは不要になる。`source_service`ごとの許可`action`プレフィックスの検証は、ADR-0050でPhase 1では行わないことにした
3. **ackとgroup commit**: writerは、複数のリクエストのイベントをまとめて1バッチとしてClickHouseへ挿入し、コミット成功後に、そのバッチに含まれる各リクエストへ応答する。ClickHouseは小さな挿入を多数行うより大きなバッチを少数回行う方が効率的なため、リクエスト単位で挿入しない。送信元は、応答を受けるまでバッチをメモリに保持し、UNAVAILABLE等は指数バックオフで再送する
4. **at-least-once + 3層の冪等性**: exactly-onceは目指さない。[ADR-0044](0044-audit-log-storage-strategy.md)の3層（挿入ブロックの重複排除、`ReplacingMergeTree`、読み取り時の`LIMIT 1 BY id`）で重複を無害化する。層(a)の`insert_deduplication_token`は、**バッチ内のイベントIDから決定的に導出する**。writer内のClickHouse挿入の再試行（同じバッチ・同じtoken）にのみ効く。送信元が再送したイベントが別のバッチに入る場合は効かないため、層(b)(c)が吸収する
5. **バックプレッシャーと欠落**: `pkg/auditlog`のキューは上限つきで、満杯なら**`outcome='success'`のイベントを先に捨て、`denied`・`error`を優先して保持する**（2026-09-21追加）。キューが溢れる局面は攻撃や障害で`denied`・`error`が大量発生しているときであり、一律に新規イベントを捨てると最も監査価値の高いイベントから失われるため。キューが`denied`・`error`だけで埋まった場合は、そこで初めて新規イベントをドロップする。ドロップ数は`outcome`別にメトリクスへ記録する。writerが過負荷ならRESOURCE_EXHAUSTED/UNAVAILABLEを返し、送信元はキューで吸収する。writerやClickHouseの停止が、送信元のキュー容量を超えて続いた場合もドロップする
6. **検証失敗の扱い**: writerはイベント単位の拒否を応答で返し、メトリクスとログ（イベントID）に記録する。送信元は拒否されたイベントを再送しない。黙って捨てない。dead-letter topicは持たない
7. **失敗の記録**: `outcome`が`denied`・`error`のイベントも、業務トランザクションの成否とは独立に記録する
8. **許容する欠落経路**: 次の3つを許容する。「操作は実行されたが記録がない」ことが起こりうるため、テナント向けドキュメントでは、監査証跡の網羅性を保証しない旨を明記する。
   - (a) 送信元プロセスのクラッシュ時にキュー内にあった未送信イベント
   - (b) キュー溢れによるドロップ
   - (c) writer・ClickHouseの停止が送信元のキュー容量を超えた場合のドロップ
9. **`pkg/auditlog`が窓口**: gRPC固有の型は`pkg/auditlog`の内側に閉じる。送信元サービスはこのライブラリだけを呼ぶ
10. **見直しの条件**: 次のいずれかを満たした場合、audit-writerをingest gatewayとClickHouse writerに分け、間にKafka等のブローカーを追加することを再検討する。この場合も`pkg/auditlog`が窓口なので、送信元の実装は変わらない。
    - 流入が10万イベント/s級になる（この規模ではブローカーが緩衝として妥当になる）
    - 「1件も欠落しない」が必須要件になる（送信元のtransactional outboxの追加も併せて検討する）
    - 複数の購読者が必要になる（SIEM連携、テナント向けストリーム公開など）
    - ベンチマークで欠落率が許容を超える
    - Go以外の送信元が加わり、`pkg/auditlog`相当のクライアント側ロジック（バウンデッドキュー、`outcome`優先のドロップ、再送、ingest用トークンの取得、メトリクス）を言語ごとに再実装する負担が問題になる。ingest RPCはprotoから任意の言語でクライアントを生成できるため、ワイヤ互換性は理由にならない。問題になるのはクライアントロジックの重複だけである。この場合は、送信元とwriterの間にノードローカルの中継エージェントを置くこと（Alternative 9）を再検討する（2026-09-21追加）
    - `pkg/auditlog`の変更のたびに全送信元サービスを再デプロイする負担が、実際に問題になる。同上（2026-09-21追加）
11. **必ず記録する操作の範囲（2026-11-20追加、DES-10、判断: lon9）**: 配送は引き続きbest-effort（Decision 8）とし、transactional outboxも同期送信も入れない。そのうえで、次の特権操作は**記録の呼び出しを必ず実装する対象**（網羅の要件）とする。配送の保証ではなく、「記録する呼び出しが無い」ことを欠陥として扱う、という意味である。
    - Workload Identityのトークン交換（成功・拒否）
    - GitHub Appのインストールトークンの発行（private repoのBuild用、ADR-0121）
    - orchestrator等のシステム（reconciler）が行うNamespace・RoleBinding・NetworkPolicyなどの作成・削除。人の操作と区別できるよう、`actor`にシステムのサービスアカウントを入れる
    - 量が多いWorkload Identityの交換は、成功の記録を`pkg/auditlog`のキュー優先度（Decision 5）で最初に捨てられる側に置いてよい。`denied`・`error`は捨てない
    - ホット層（ClickHouse）の行の改ざんは検知しない。改ざん検知は、アーカイブ層の署名付きマニフェストとバケットバージョニング（[ADR-0065](0065-bucket-creation-owned-by-environment-reconciler-versioning-for-overwrite-protection.md)）で行う。Object Lockは入れない
    - 実装はレビュー対応のIMP-70で行った（完了）

## Alternatives Considered

### Alternative 1: Apache Kafka（ADR-0047）
- **Pros**: 耐久性が複製を基本に成り立つ。緩衝と再処理（リプレイ）に強い。10万イベント/s級でも水平に伸びる
- **Cons**: ブローカー3台以上、topic/ACL・認証情報の運用が要る。想定ピーク500件/sに対しては桁違いに過剰
- **Why not**: 想定量（平均25件/s、ピーク500件/s以下）に対して運用コストが見合わない。起草時の仮置きだった1万件/sでも過剰と判断していたが、確定値はさらに2桁小さい。見直しの条件（Decision 10）を満たした場合の移行先として残す

### Alternative 2: 送信元のtransactional outbox + gRPC ingest
- **Pros**: 業務変更と同一トランザクションで記録でき、送信元のクラッシュ時の欠落を防げる。想定量（平均25件/s、ピーク500件/s以下）なら、各サービスのDBへの負荷は十分許容できる
- **Cons**: 業務DBへの書き込みが上乗せされ、少数のサービスに偏ると負荷が集中する。挿入と削除の繰り返しでdead tupleも増える。各サービスにリレー処理と`pkg/auditlog`のoutbox対応が要る。DBを持たないサービスには別の手段が要る。業務がロールバックされた場合の失敗記録には別経路が要る
- **Why not**: 「1件も欠落しない」が必須要件ではないため、この複雑さは不要。要件が変わった場合の強化策として残す（Decision 10）

### Alternative 3: NATS JetStream（ADR-0045の初版）
- **Pros**: 軽量で、テナント向けPubSubと基盤を共有できる
- **Cons**: 耐久性設定（`sync_interval: always`）でスループットが数百msg/s程度に制限されるという記述はADR-0045由来で未検証。Jepsenの[NATS 2.12.1分析](https://jepsen.io/analyses/nats-2.12.1)が報告した耐久性の未解決の指摘がある
- **Why not**: ブローカーなしで足りるため、監査ログのために評価する必要がない

### Alternative 4: 送信元サービスから直接ClickHouseへ書き込む
- **Pros**: 構成要素が減る
- **Cons**: 全サービスがClickHouseの接続情報を持つ。送信元の詐称をサービス単位で構造的に防げない。ClickHouseの一時障害が業務サービスに波及する。バッチ化を各サービスが個別に行うことになり効率が悪い
- **Why not**: ingest RPCを挟めば、検証・バッチ化・障害分離をwriterに集約できる

### Alternative 5: 耐久ログを自作する（ZeroMQ等）
- **Pros**: ブローカーの運用を避けられる
- **Cons**: ZeroMQはライブラリで、永続化・複製・ackがない。ディスクへの追記ログ、クラッシュ復旧、複製、リーダー選出、保持期間管理を自作することになる。ライセンス（libzmqはLGPL-3.0のはずだが未確認）が非コピーレフト方針と合わない可能性がある
- **Why not**: 監査ログの欠落を防ぐ部分を自前で検証するコストが大きい。ブローカーなしのingestなら、耐久性の責任はClickHouseに寄せられる

### Alternative 6: Redpanda / Apache Pulsar
- ADR-0047のAlternative 2・3を参照。Redpandaはライセンス（BSL）、Pulsarは構成要素の多さが理由で、この決定でも採用しない

### Alternative 7: writer側にローカルディスクのspoolを置き、ディスク追記の時点でackする（2026-09-21追加）
- **Pros**: ackがClickHouseのコミットに依存しなくなり、ClickHouseの遅延が送信元のキューへ逆流しない。欠落経路(c)（writer・ClickHouseの停止がキュー容量を超える）を実質的に消せる。Kafkaを立てずに緩衝とリプレイの一部が得られる
- **Cons**: **writerがステートフルになる**。Kubernetes上ではStatefulSet + PVCが要り、「writerレプリカ数でステートレスにスケールする」という本ADRのPositiveが崩れる。ノードが失われたときのspoolの回収、spool自身の保持期間管理、クラッシュ時の整合（部分書き込みの切り詰め）を自前で実装・検証することになる。結局「小さなブローカーの自作」に近づく（Alternative 5と同根）
- **Why not**: 欠落を許容すると決めた（Decision 8）以上、この複雑さに見合わない。ただしDecision 10の見直しで「欠落不許容」になった場合、**Kafkaの前に検討すべき選択肢**として残す。送信元のoutbox（Alternative 2）より影響範囲が狭く、1か所（writer）の変更で済む

### Alternative 8: `async_insert` + `wait_for_async_insert=0`でackを早める（2026-09-21追加）
- **Pros**: 実装が最も小さい。ClickHouseのバッファリングに任せられ、writerのバッチ化ロジックを軽くできる
- **Cons**: ClickHouseがディスクへ書く前に成功を返すため、ClickHouseの障害時に**ackしたイベントが失われる**。送信元は「成功した」と判断して再送しないので、欠落が検知されないまま起きる。`insert_deduplication_token`との併用可否も未検証（「実装着手前の検証項目」）
- **Why not**: 欠落を許容するとはいえ、Decision 8で列挙した(a)(b)(c)は**送信元が検知できる**経路（ドロップ数をメトリクスに出せる）である。ackを返した後の暗黙の欠落は、それらとは質が違う。`wait_for_async_insert=1`なら耐久性は保たれるが、それはgroup commitと同じ性質になり、この案の利点が消える

### Alternative 9: ノードローカルの中継エージェント（DaemonSet）を送信元とwriterの間に置く（2026-09-21追加）
送信元 → ノードのUDS → エージェント（DaemonSet）→ audit-writer、という構成。[ADR-0010](0010-unix-domain-socket-for-node-agent.md)の`pkg/authz`とNode Agentの関係と同じ形になる。
- **Pros**: (1) 送信側の変更（再送ポリシー、バッチ設計、プロトコル）を、送信元サービスの再デプロイなしに反映できる。(2) Go以外の送信元が、`pkg/auditlog`相当のクライアント側ロジック（キュー、ドロップ方針、再送、トークン取得）を再実装せずに済む。ただしingest RPCはgRPCなので、protoからのクライアント生成自体は言語を問わずでき、この利点はワイヤ互換性ではなくクライアントロジックの共有に限られる。なお送信元はcontrol planeの信頼済みシステムサービスに限られ（[audit-log-design.md](../design/audit-log-design.md) 3.1章）、テナント側ワークロードは対象外である。(3) 送信元プロセスのクラッシュによる欠落（Decision 8の(a)）を減らせる。ただしエージェント自身のクラッシュでは失う。ディスクspoolまで持つとAlternative 7と同じくステートフルになる
- **Cons**: (1) ホップが1つ増え、障害点とバッファ容量の設計（欠落経路(c)）が増える。(2) **送信元の識別が弱くなる**。writerから見たピアがエージェントになるため、`source_service`の照合（[ADR-0050](0050-audit-log-ingest-authn-authz.md)）を、エージェントによるUDSのpeer credentialでの識別と代理申告に頼るか、送信元のtokenを透過的に渡すかのどちらかになる。前者はエージェントを信頼の要にし、後者はこの案の利点の一部を失わせる。(3) hostPathのマウント漏れ（ADR-0010のRisks）が、フォールバックではなく監査の欠落に直結する。(4) ノード数ぶんの常駐リソースがかかる
- **Why not**: 想定量（平均約25件/s）とGoの共有ライブラリ前提では、(1)(2)の利点が小さく、コストが上回る。バックエンド（writerの裏側）の差し替えは、Decision 9の`pkg/auditlog`とwriterのgRPC境界ですでに送信元から隠れており、DaemonSetを置かなくても得られる。同じDaemonSet判断の前例として、[ADR-0039](0039-otel-collector-central-deployment-not-daemonset.md)（[ADR-0009](0009-daemonset-over-sidecar-for-l1-cache.md)はキャッシュ共有という固有の理由があった）。Decision 10の見直し条件（Go以外の送信元、再デプロイ負担）を満たした場合の候補として残す

### Alternative 10: writerを廃止し、DaemonSetのエージェントから直接ClickHouseへ書き込む（2026-09-21追加）
Alternative 4（送信元から直接書き込む）の派生。
- **Pros**: 構成要素が減る。Alternative 9の利点(1)(2)が得られる
- **Cons**: (1) **資格情報と権限の分離が崩れる**。今はwriterだけがClickHouseの`INSERT`権限を持ち、ingest専用audienceのトークンを検証する（[audit-log-design.md](../design/audit-log-design.md) 3節）。この案では全ノードにClickHouseの書き込み資格情報を配ることになり、ノードやエージェント1台の侵害で、過去日時のイベントの注入や他サービスを名乗るイベントの書き込みが可能になる。(2) **書き込み時の検証の置き場がなくなる**。`source_service`と認証済みピアの照合、`occurred_at`の許容窓（4.1節）、`retention_class`の付与をClickHouseは強制できない。エージェントに移すと、信頼の要がノード数ぶんに増える。(3) group commitとdedup tokenがノードごとに分断され、バッチが小さくなる（ClickHouseは小さな挿入の多発に弱い）。(4) ClickHouseの一時障害への対処（リトライ、バックプレッシャー）が全ノードに分散する
- **Why not**: Alternative 4と同じ理由に加え、資格情報の配布先がノード数ぶんに広がる。writerに集約した検証・バッチ化・障害分離は、この設計の防御の要である。中継が必要ならAlternative 9のように、writerの手前に置く

## Consequences

### Positive
- 運用コンポーネントが減る。Kafka（ブローカー、topic、ACL、認証情報の払い出し・ローテーション）が不要になる
- ADR-0044のKafka依存（`(topic, partition, offset)`由来のdedup token、パーティション数によるスケール）が消え、writerはステートレスにレプリカ数でスケールする
- 失敗（`denied`・`error`）の記録が、業務トランザクションと独立に、自然に成立する
- 送信元の詐称防止が、ingest RPCのサービス間認証に一本化される

### Negative
- **欠落を許容する**: 6章の(a)(b)(c)。「操作は実行されたが記録がない」ことがありうる。監査証跡としての網羅性を保証しない
- **リプレイができない**: writerやClickHouseの障害後に再処理する元がない。緩衝は送信元のキュー（メモリ）のみで、容量は小さい
- **層(a)の冪等性が弱い**: 送信元の再送が別のバッチに入ると効かず、(b)(c)に頼る。重複が読み取りで見える期間が延びる可能性がある
- **複数の購読者に配れない**: SIEM連携やテナント向けストリーム公開が必要になったら、ブローカーの追加が要る（Decision 10）
- writerが送信元の書き込みを直接受けるため、writerの可用性とレイテンシが送信元のキューの挙動に影響する

### Risks
- **想定量は見積もりであって実測ではない**（平均25件/s、ピーク500件/s以下。Context参照）。前提（10万Project、1Projectあたり1日20操作）が実態と乖離すれば変わる。実際の量が10万件/s級に達すれば、Decision 10の見直しの条件に該当する。ベンチマーク（Phase 2）で1万件/s維持を確認し、実測容量の30%を持続的に超えたらスケールアウトする（[audit-log-design.md](../design/audit-log-design.md) 7章）
- **group commitのレイテンシ**: ackがClickHouseのコミットに依存するため、送信元のキューの滞留時間が伸びる可能性がある。送信キューの容量とレイテンシは未検証
- **gRPCの負荷分散**: 送信元のクライアント側負荷分散が、writerの増減に追従できるかが未検証（長寿命の接続は偏りやすい）
- **サービス間認証の方式**: [ADR-0050](0050-audit-log-ingest-authn-authz.md)で決定（2026-09-21）。ADR-0049のclaim実装に依存する
- **`async_insert`とdedup tokenの併用**: `wait_for_async_insert=1`かつ`async_insert_deduplicate=1`では、同じtokenの再送が重複排除されることを確認した（2026-09-21、`db/auditch/semantics_test.go`）。ただし採用しない（Alternative 8）

### 実装着手前の検証項目（2026-09-21に検証）
- ✅ **`insert_deduplication_token`と`async_insert`の併用**: 上記のとおり併用できる。tokenの挙動（同じtokenで別のバッチは黙って捨てられる）は[ADR-0044](0044-audit-log-storage-strategy.md)の検証項目に記録した。writerはtokenをバッチ内のイベントIDから決定的に導出する
- ✅ **group commitのレイテンシ**（粗い測定。単一ノード、`insert_quorum=1`、ローカルのコンテナ、各30回）: 1バッチの挿入は、1件で約9.6ms、100件で約11ms、1,000件で約12ms（p50）、10,000件で約16ms（p50）で、**1,000件まではバッチサイズにほとんど依存しない**。p99は1〜1,000件で12〜25ms。したがって、想定ピーク500件/s（設計書7章）は、group commitで多数のリクエストを1バッチにまとめれば、挿入のレイテンシに対して十分な余裕がある。**未確認**（Phase 2のベンチマークで測る）: 2レプリカ・`insert_quorum=2`・ネットワークを挟んだ場合、送信キューの適切な容量、重複率
- ✅ **gRPCのクライアント側負荷分散**（grpc-go v1.83.2、`resolver/manual`で検証）: `round_robin`は複数のwriterに均等に振り分け（2台で20/20）、リゾルバがレプリカの追加を通知すると新しいレプリカにも配送される。**一方、grpc-goのDNSリゾルバは、接続が切れたときと`ResolveNow`のときにしか再解決しない**（`NewClient`の既定スキームは`dns`）。サーバーの`MaxConnectionAge`の既定は無限で、健全な接続のままでは再解決が一度も起きない（検証で0回）。`MaxConnectionAge`を設定すると、接続の更新のたびに再解決が起きる（`MaxConnectionAge=1s`の検証で3回）。**決定: audit-writerのgRPCサーバーは`MaxConnectionAge`（と`MaxConnectionAgeGrace`）を設定する**。送信元は`dns:///`のheadless Serviceと`round_robin`で接続し、writerのスケールアウト・スケールインが、`MaxConnectionAge`の周期で送信元に反映される

## Related

- [ADR-0047](0047-audit-log-ingest-via-kafka.md): 本ADRによりsupersededされる。Kafka採用の分析（構成・topic設計・耐久性設定）は、見直しの条件を満たした場合の参照として残る
- [ADR-0044](0044-audit-log-storage-strategy.md): ストレージ戦略。writerのdedup tokenの導出元が、本ADRでバッチ内のイベントIDに変わる
- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md): NATS JetStreamは、テナント向けPubSubと内部通知にのみ用いる。監査ログには使わない
- [ADR-0009](0009-daemonset-over-sidecar-for-l1-cache.md)・[ADR-0010](0010-unix-domain-socket-for-node-agent.md)・[ADR-0039](0039-otel-collector-central-deployment-not-daemonset.md): DaemonSetの採否の前例。Alternative 9・10の比較元
- [ADR-0050](0050-audit-log-ingest-authn-authz.md): ingestの認証・認可。Alternative 9でピアの識別が弱くなる点の根拠
- [audit-log-design.md](../design/audit-log-design.md) 3.1章・6章・7章
