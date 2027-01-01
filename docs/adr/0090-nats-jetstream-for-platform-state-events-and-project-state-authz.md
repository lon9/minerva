# ADR-0090: サービス間の状態イベントにNATS JetStream（Platformクラスタ）を使い始め、Project状態の認可反映を最初の用途とする

**Date**: 2026-09-29
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md) Decision 5（「最初の利用者が着手されるまで構築しない」の条件を、本ADRが満たす。適用範囲にPlatformの状態イベントを加える）、[ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md) Risks（`DELETE_REQUESTED`中の書き込みの止め方の未決事項を解消）

## Context

ADR-0074は、`DELETE_REQUESTED`中のProjectへの書き込みをどう止めるかを未決事項に残した。案は、(1)各サービスがProject Service経由で`ACTIVE`を確認する、(2)IAMの`CheckPermission`がProject状態を見る、の2つだった。

(2)を選ぶには、Project状態をIAMの認可判定へ反映する経路が要る。

- **IAMがProject RPCを引く（pull）**: ProjectはIAMの`CheckPermission`で自身のRPCを認可している。IAMがProjectを同期で呼ぶと循環依存になり、Projectの障害が全サービスの認可の失敗に波及する。即時反映には、結局、変更の通知が要る
- **ProjectがIAMを直接呼ぶ（push）**: 状態を必要とするサービスが増えるたびに、Projectが宛先を知って呼ぶ必要が出る。今後、サービス間で「状態の変化を、複数のサービスが任意に購読する」連携が増える見込みである（ユーザー指示 2026-09-29）

**既存の決定との関係**: [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md)はNATS JetStreamを採用した（proposed）が、適用範囲をテナント向けPubSubに絞り、Platformクラスタの構築は「最初の利用者が着手されるまで」先送りしていた。[ADR-0053](0053-notification-ingest-without-broker.md)・[ADR-0048](0048-audit-log-ingest-without-broker.md)は、通知と監査ログのingestをブローカーなしにした。その理由は「現時点で購読者が1つで、複数購読者・リプレイの要件が存在しない」ことだった。**今回は、複数の購読者を持つ状態イベントという、その前提が変わる最初の利用者が現れた。** 通知・監査ログのingestは、本ADRの対象外であり、ブローカーなしのまま変えない。

## Decision

### 1. Platformクラスタを、サービス間の状態イベントに使い始める

ADR-0045 Decision 5の条件（最初の利用者の着手）を満たしたので、Platformクラスタ（`PLATFORM` Account）を立てる。用途は「発行元が状態変化を宣言し、購読側が任意に受け取る」非同期イベントに限る。**同期の制御・問い合わせ（`CheckPermission`、`OnProjectDeleted`のポーリング等のgRPC）は置き換えない**。ADR-0074の削除カスケードは、完了確認と依存順の制御が要るため、引き続きgRPCで行う。

**ADR-0045が着手時の再確認を求めていた事項（2026-09-29に確認）**: Jepsenが報告したデフォルトのfsync窓による、ack済みメッセージの欠落（[nats-server#7564](https://github.com/nats-io/nats-server/issues/7564)）は、この日時点で**Openのまま**である。したがって、ADR-0045 Decision 2の耐久性設定（`sync_interval: always`・本番R3・`PubAck`待ち・`Nats-Msg-Id`・保持上限・受け側DBコミット後のAck）を必須とし、さらに下記Decision 3の「照合の再発行」を、欠落への最後の備えとする。

### 2. Subject・Stream・ペイロード

- Subject: `paas.<発行元サービス>.<エンティティ>.<イベント>[.<キー>]`。発行元は自分の名前空間`paas.<自サービス>.>`にだけ発行する
- **最初のStream `PROJECT_STATE`**: subject `paas.project.state.<project_id>`、`MaxMsgsPerSubject=1`（Projectごとの最新状態のみ）、ファイルストレージ、`MaxBytes`の上限つき。新規の購読者や取りこぼした購読者は、再生するだけで全Projectの最新状態に追いつく（別の初期状態取得APIを要さない）
- ペイロードはprotobuf（`proto/paas/events/v1`、buf管理）: `ProjectStateChanged{project_id, state, state_version, occurred_at}`。`state_version`はProjectごとに単調増加し、購読側は保存済み以下の`state_version`を無視する（重複・順序逆転に対して冪等）
- NATS固有の型は`pkg/eventbus`の内側に閉じ、サービスのビジネスロジックへ漏らさない（ADR-0045 Decision 7）

### 3. 発行の信頼性: Transactional Outbox＋照合の再発行

- 発行元は、自分のDBの`outbox`表に、状態更新と**同一トランザクション**で行を書く。リレーが未送信行をJetStreamへ`PubAck`待ちで発行し（`Nats-Msg-Id`にoutboxのidを付ける）、成功後に送信済みにする。NATSの停止中も発行元のRPCは失敗せず、outboxに溜まる
- **照合の再発行**: JetStream側の欠落（上記のfsync窓等）に備え、Project Serviceは`ACTIVE`以外のProjectの現在状態を、一定周期（既定1時間）で再発行する。Streamは派生データで、正はProjectのDBである。再発行は`state_version`により冪等

### 4. 購読: 耐久Consumer・明示Ack・冪等ハンドラ

購読側は名前付きの耐久Consumer（明示Ack、`MaxDeliver`と`NakWithDelay`による再試行）を使い、DBコミット後にAckする。`MaxDeliver`超過の扱い（デッドレター）は、最初の用途では設けず、Consumerの状態を監視する。

### 5. 最初の用途: Project状態の認可反映

- Project Serviceは、状態遷移（`DELETE_REQUESTED`／`ACTIVE`への復元／`DELETING`／`DELETED`）のたびに、outbox経由で`ProjectStateChanged`を発行する
- IAM Adminが`PROJECT_STATE`を購読し、IAMのDBの`project_states(project_id, state, state_version)`に保存する。保存後、当該Projectのキャッシュを無効化する（既存の`InvalidateProject`）
- 実効権限の計算は、Projectの状態を織り込む。状態の参照はキャッシュミス時だけで、ホットパスに問い合わせは増えない。効果は次の通り（Operatorは除く）:
  - `ACTIVE`: 変更なし
  - `DELETE_REQUESTED`: reader tierを残し、書き込み・管理系を落とす。復元に必要な`project.project.delete`は残す
  - `DELETING`: 変更なし（マスクしない）。カスケードは依存順に各サービスを呼び、全サービスがIAMに依存する。依存元の後片付け（例: Buildのfinalizerがレジストリのタグを消す）は、IAMの段がProjectのRoleBindingを消すまで付与済みの権限で動く必要がある。マスクを`DELETING`への遷移時に掛けると、先行する段が`PermissionDenied`で成果物（タグ・Buildログ）を漏らし、finalizerの打ち切りタイムアウト（ADR-0083）まで待たされる（2026-10-29にKindで実測）。IAMの段が終われば、RoleBindingが無いので権限は自然に空になる。代償として、`DELETE_REQUESTED`で落とした書き込み権限が`DELETING`の間（カスケードの所要時間）だけ戻る
  - `DELETED`: すべて拒否する

### 6. 障害時の挙動

- NATSの停止: 発行元はoutboxに溜め、復旧後に送る。購読側は最後に受けた状態のまま動作する（fail-static）。停止中に`DELETE_REQUESTED`へ遷移したProjectは、復旧までの間、書き込みが通りうる。この窓はNATSの可用性で決まる
- 状態の欠落・不整合: Streamの再生と、Decision 3の照合の再発行で収束する

### 7. セキュリティ（配備時の要件）

サービスごとの専用のNATS資格情報と、Subject単位の権限（発行は自サービスの名前空間のみ、購読は許可リスト）、TLSを、本番の配備で必須にする（ADR-0045 Decision 6）。`PLATFORM` Accountには`max_file`等の上限を必ず設定する。開発環境は認証なしでよい。この設定は配備の作業（Helm等）で行い、本ADRの実装範囲外とする。

### 8. テスト

購読・発行のテストは、`nats-server`をプロセス内に組み込んだテスト用サーバー（`pkg/eventbus/natstest`）で行う。Dockerを要さず、WSL2のDocker不安定（AGENTS.md）の影響を受けない。

## Alternatives Considered

### Alternative 1: ProjectがIAMを直接呼ぶ（push）
- **Pros**: 追加の基盤が要らない
- **Cons**: 状態を必要とするサービスごとに、Projectが宛先を知って呼ぶ。今後の連携が増えるほど結合が広がる
- **Why not**: サービス間イベントを増やす前提では、購読者を発行元が知らない構造が要る

### Alternative 2: IAMがProject RPCを引く（pull）
- **Pros**: Projectは購読者を知らない
- **Cons**: ProjectとIAMの同期の循環依存。Projectの障害が全サービスの認可の失敗に波及する。即時反映には結局、通知が要る
- **Why not**: 認可のホットパスに、他サービスの可用性を持ち込む

### Alternative 3: 各サービスがProject Serviceで`ACTIVE`を確認する（ADR-0074案1）
- **Pros**: IAMに状態を持たせない
- **Cons**: 全サービスがProject Serviceに同期依存する。書き込みごとの呼び出しか、サービスごとのキャッシュ実装が要る
- **Why not**: 依存とキャッシュ実装が、サービス数だけ増える

### Alternative 4: NATSのKV（JetStream KV）を使う
- **Pros**: 「最新値」の意味が明示的で、Watch APIがある
- **Cons**: 履歴が要るイベントや、キーを持たないイベントを表せない
- **Why not**: 汎用のイベント基盤としては、Streamを直接使う方が適用範囲が広い。最新値の意味は`MaxMsgsPerSubject=1`で得られる

### Alternative 5: 通知・監査ログのingestもNATSへ寄せる
- **Pros**: 基盤が1つに揃う
- **Cons**: ADR-0048/0053が、ブローカーなしを選んだ理由（低頻度・購読者1つ・リプレイ不要）は今も成り立つ。移行の利益がない
- **Why not**: 対象外。前提が変わったのは、複数購読者を持つ状態イベントだけである

## Consequences

### Positive
- 発行元が購読者を知らずに済み、今後のサービス間連携が、Subjectを足すだけで増やせる
- `MaxMsgsPerSubject=1`のStreamで、新規・取りこぼした購読者が、再生だけで最新状態に収束する
- 認可判定のホットパスに、他サービスへの問い合わせが増えない
- outboxにより、NATSの停止中も発行元のRPCは影響を受けない
- Dockerに依存しないテストができる

### Negative
- 運用する基盤が1つ増える（Platformクラスタ）。開発環境・Helm・監視・資格情報の管理が要る（ADR-0045が先送りしていたコストが発生する）
- outbox表とリレー、照合の再発行を、発行元ごとに持つ
- イベントの遅延が、そのまま反映の遅延になる（最終的整合）

### Risks
- **JetStreamの耐久性**（#7564がOpen）: `sync_interval: always`とR3、outbox、照合の再発行で緩和する。`sync_interval: always`により、スループットは数百msg/sに制限されるが、Project状態の遷移は低頻度で十分である
- NATSの停止中は、`DELETE_REQUESTED`後も書き込みが通りうる。本番のレプリカ構成と監視で許容範囲に収める
- 認可の判定に使うデータがイベント経由になるため、購読の遅延・停止を検知できないと、古い認可が残る。Consumerの遅延（pending数、最終Ack時刻）をメトリクスとして監視する
- ADR-0045はproposedのままである。本ADRは、そのうちPlatformクラスタの部分を実際に採用する。テナント向けPubSub側の判断（Tenantクラスタ）は、引き続き先送りとする
- `MaxDeliver`超過のイベントは、最初は手当てしない。必要になった時点でデッドレターを設計する

## 追記（2026-10-07）: 購読者の現状と見直し条件

ADR-0100が`PROJECT_SERVICES`ストリームを足した結果、Streamは2本（`PROJECT_STATE`・`PROJECT_SERVICES`）になったが、**購読者はどちらもIAM Adminのみ**である。本ADRの動機である「複数のサービスが任意に購読する」状態は、まだ実現していない。購読者が1つである点は、[ADR-0053](0053-notification-ingest-without-broker.md)・[ADR-0048](0048-audit-log-ingest-without-broker.md)がブローカーなしを選んだ前提と同じである。NATSを維持する理由は、(a)IAMがProjectを同期で引くと循環依存になること、(b)outboxと再生で取りこぼしから収束させる必要があること、の2点であり、購読者数ではない。

**見直しの条件**（ADR-0053 Decision 6と同型）: 次の両方がそろった場合、NATSをやめ、`pkg/platformevents`型のgRPC pushとProject→IAMの周期照合へ寄せることを再検討する。

- 本ADRの採用から**6か月（2027-03-29）**を過ぎても、IAM Admin以外の購読者が現れない
- Platformクラスタの運用コスト（Helm・監視・資格情報・fsyncの設定管理）が、購読者追加の見込みに見合わないと判断される

購読者が1つ増えた時点（例: 他サービスがProject状態を直接知る必要が出た）で、この見直しは不要になる。

**実装との差異（2026-10-07時点）**:
- Decision 3の「`outbox`表」は、実装では`projects`の`state_version`/`published_state_version`、`services_version`/`services_published_version`の2列組（表を足さないoutbox）である（ADR-0100）。リレーと照合の再発行は予定どおり
- Risksの「Consumerの遅延（pending数、最終Ack時刻）のメトリクス」は**実装済み**（2026-10-07、`eventbus.WithMeter`）。購読側（iam-admin）が、Consumerごとに`minerva.eventbus.consumer.pending`・`.ack_pending`・`.redelivered`・`.last_ack_timestamp`（属性`stream`・`consumer`）を出す。`Info`の取得に失敗した間は系列が欠落するため、**欠落の検知**もアラートに含める。`last_ack_timestamp`は、一度もAckしていないConsumerでは出ない。しきい値のアラート定義は本番のPrometheus配備と一緒に行う
- 照合の再発行（Decision 3）の対象は、ACTIVE以外のProjectに加えて**状態が一度でも変わったProject（`state_version > 0`）**とする（2026-11-14、IMP-22）。ACTIVEへ戻る遷移のメッセージが失われても、IAMに停止状態が残らない。サービスの有効化（ADR-0100）も同様に、`services_version > 0`のProject（最後のサービスを無効化して空になったものを含む）を再発行する。Consumerが`MaxDeliver`（既定10）回目の配送に失敗した場合は`minerva.eventbus.consumer.delivery_exhausted`（属性`stream`・`consumer`）を加算する。このメッセージは次の照合（1時間以内）まで再配送されないので、アラートは増加を検知する。
- Decision 7（サービスごとの資格情報・Subject権限・TLS）は未実装（`eventbus.Connect`は認証・TLSのオプションを持たない）。`deploy/dev/compose/nats`にHelm chartはなく、`sync_interval: always`は開発用の`deploy/dev/compose/nats/nats.conf`にだけある。本番のR3は`*_NATS_REPLICAS`で渡せる

## Related

- [ADR-0045](0045-nats-jetstream-as-platform-message-broker.md): NATS JetStream採用と耐久性設定・Account・認証。本ADRが適用範囲を広げる
- [ADR-0053](0053-notification-ingest-without-broker.md)・[ADR-0048](0048-audit-log-ingest-without-broker.md): 通知・監査ログのingestはブローカーなしのまま。対象外
- [ADR-0074](0074-project-lifecycle-soft-delete-and-async-cascade.md): 状態遷移とカスケード。本ADRが未決事項を解消する
- [ADR-0075](0075-service-lifecycle-declaration-in-service-operator-contract.md): 全サービスがIAMにHARD依存する。IAMが状態の購読側になる根拠
