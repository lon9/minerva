# ADR-0094: レジストリのトークン拒否は対象Projectに帰属させ重複を抑制する。トークンの`sub`はprincipal IDのみとする

**Date**: 2026-10-01
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0073](./0073-container-registry-as-independent-project-scoped-service-with-token-auth.md)のトークンエンドポイントは、scopeごとに`CheckPermission`を呼び、許可されないactionを空にして返し、**scopeのProjectに**`outcome=denied`の監査イベントを記録する（`services/registry/token_handler.go`の`recordIssued`）。Phase 1レビューで次の2点が未決のまま残った。

1. 任意の有効な資格情報で他Projectのscope（`repository:<他project_id>/x:push`）を要求すると、そのProjectの監査ログに`denied`が書ける。帰属を変えるべきか。
2. トークンの`sub`にprincipalの種別を含めるか。

既存の事実:

- 認可の拒否はハンドラが`denied`で記録するのが監査設計の方針（audit-log-design.md 冒頭・6章）。記録先は操作の対象Project。ForwardAuthの401は主体もProjectも不明で注入経路にもなるため記録しない（ADR-0050）。
- 注入できるのは、認証済みの`actor_id`・`actor_type`（資格情報から決まり偽装できない）と、OCI文法で検証済み・255文字以下のリポジトリ名のみ。1リクエストのscope数は`MaxScopesPerRequest`で制限される。`denied`は監査キューの優先レーンに入り、満杯でも捨てられにくい（`isPriority`）。
- 監査writerのレート制限は`source_service`単位で、Project単位ではない。
- zotは`sub`を認可に使わない。`accessControl`は設定しておらず、判断は`access`クレームだけで行う。`sub`はzotのログと、registry-admin自身のトークン（`sub=registry-admin`）・kubeletトークンの識別にのみ現れる。

## Decision

1. **`denied`は引き続き対象Projectに記録する。** 他Projectへの権限のない要求は、そのProjectのOwnerにとって見る価値のあるセキュリティシグナルであり（Google CloudのAudit Logsと同じく、拒否は資源側に残す）、他サービスの`denied`の扱いと揃う。platform用の内部Projectへ付け替えると、被害を受ける側が気づけなくなる。実在確認のためのProject Serviceへの問い合わせは追加しない（トークン発行の依存と遅延が増える）。
2. **ただし書き込み量を抑える。** 同一の（principal、project_id、repository、要求action）の`denied`は、プロセス内で一定時間（既定60秒）に1件だけ記録し、抑制した件数を`registry_audit_denied_suppressed_total`のメトリクスに出す。`docker login`の再試行や、スクリプトの繰り返しがノイズになるのを防ぐ。成功イベントは抑制しない。dedupeの状態は上限つきのLRU（既定10,000件）とし、メモリが際限なく伸びないようにする。
3. **Project単位のレート制限は監査側に作らない。** 偽の`project_id`を大量に作って書く攻撃は、`source_service`単位の既存のレート制限と、本ADRのdedupe・`MaxScopesPerRequest`で十分に抑えられる。実在しないProjectのイベントは、Projectの保持期間でプルーニングされる。
4. **`sub`はprincipal IDのみとする。種別（user/service account）のプレフィックスは付けない。** zotは`sub`で認可しないため判断に影響せず、種別は監査イベントの`actor_type`が持つ。principal IDはUUIDでユーザーとサービスアカウントで衝突せず、`registry-admin`のような固定値とも衝突しない。プレフィックスを付けると、既存のトークンとログの形が変わるだけで利点が無い。

## Alternatives Considered

### Alternative 1: 権限のないProjectへの`denied`は内部用Projectに記録する
- **Pros**: 他Projectの監査ログに第三者が書き込めない。
- **Cons**: 試行された側のOwnerには見えない。他サービスの方針（対象Projectに記録）と食い違う。
- **Why not**: 監査の目的（資源の持ち主が不審な試行を見られること）に反する。

### Alternative 2: 権限のない主体の`denied`は記録せず、メトリクスとログに留める
- **Pros**: 書き込み経路が無くなる。
- **Cons**: 他Projectを探る試行の証跡がテナントに残らない。
- **Why not**: 認可の拒否を記録する方針に反する。dedupeで量を抑えれば足りる。

### Alternative 3: トークン発行時にProject Serviceで実在を確認し、無いProjectは記録しない
- **Pros**: 偽の`project_id`への書き込みが無くなる。
- **Cons**: すべてのトークン発行にProject Serviceへの依存と往復が加わる。
- **Why not**: 得るものに対して依存が重い。

### Alternative 4: `sub`を`user:<id>`/`sa:<id>`の形にする
- **Pros**: zotのログだけで種別が分かる。
- **Cons**: 既存の形が変わる。種別は監査イベントに既にある。
- **Why not**: 利点が無い。

## Consequences

### Positive
- 他Projectへの探索が、そのProjectのOwnerに見える。
- 繰り返しの`denied`でログが埋まらない。
- トークンの形は変わらず、追加の依存も無い。

### Negative
- dedupeでprocess再起動時にカウントが戻り、同じ`denied`が再記録される（許容）。
- 複数レプリカでは、レプリカごとにdedupeが働くため最大でレプリカ数ぶんの重複が出る（許容）。
- 偽の`project_id`への書き込みは完全には防げない（レート制限と保持期間で抑える）。

### Risks
- dedupeキーに攻撃者が選べる値（リポジトリ名）が入るため、LRUの上限がメモリ上限になる。上限を超えると古い項目が追い出され、dedupeが弱まるだけで安全性には影響しない。
- 抑制中の`denied`の最初の1件が失われると、その窓の試行が記録に残らない。`denied`は優先レーンに入るため、writer障害時以外は届く（ADR-0048の許容範囲）。
