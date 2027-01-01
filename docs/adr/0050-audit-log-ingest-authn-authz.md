# ADR-0050: 監査ログのingest RPCは、access tokenのローカル検証と信頼済みシステムサービスclaimで認証・認可する

**Date**: 2026-09-21
**Status**: accepted
**Deciders**: lon9, Claude
**Depends on**: [ADR-0049](0049-platform-status-via-access-token-claims.md)

## Context

[ADR-0048](0048-audit-log-ingest-without-broker.md)は、送信元サービスがaudit-writerの`AuditIngestService.RecordEvents`へgRPCで直接送る構成を決めた。その送信元の認証・認可の方式は、[audit-log-design.md](../design/audit-log-design.md) 7章で未確定だった。

- 「認証」の対象はユーザーではなく、**呼び出したサービスが本当にiam-adminやproject-adminなのか**の識別である。writerは、認証されたピアから`source_service`を決める（設計書3.1節）
- 既存のサービス間gRPCは、すべて`insecure.NewCredentials()`で、mTLSはどこにも実装されていない。実際に使われているサービス間認証は、HydraのClient Credentials JWTである（`project-admin`と`iam-admin`が、自身のSAのトークンを`WithPerRPCCredentials`で付ける）
- テナントのServiceAccountも、同じHydraのClient Credentialsでトークンを取得できる。ingestが「有効なトークンなら誰でも」受け付けると、テナントのSAが任意Projectに偽の監査イベントを注入できる
- ADR-0048は「記録がIAMの可用性に依存しない」ことを要件とする。ForwardAuth経由にすると、IAM自身のイベント記録が、IAM Authzを通る経路に乗る
- 信頼済みシステムサービスは、すでに`CreateTrustedRoleBinding`で任意のProjectにOwnerを付与できる（ADR-0025）。侵害された場合に偽の監査イベントを書けることは、新しい権限ではない

## Decision

1. **認証**: audit-writerは、Traefikを経由せず、gRPCインターセプタで`pkg/tokenverify`を使ってbearer tokenを**ローカル検証**する。署名（JWKS）、`iss`、`aud`、`exp`、`alg`許可リストは、既存の検証と同じ。IAMへの問い合わせはない。失敗は`Unauthenticated`
2. **認可**: [ADR-0049](0049-platform-status-via-access-token-claims.md)の`trusted_system_service` claimを**必須**とする。載っていなければ`PermissionDenied`（テナントのSAを排除する）
3. **帰属**: `source_service`は、claimの`service_name`から決める。ペイロードの`source_service`は照合のみに使い、不一致のイベントは拒否してメトリクスに記録する
4. **`source_service`ごとの許可`action`プレフィックスの照合は、Phase 1では行わない**。プレフィックス照合で防げるのはサービス間のなりすましだけで、侵害されたサービスが自身のプレフィックスで偽イベントを書くことは防げない。サービス間の帰属は、Decision 3で保つ。必要になった場合は、後から追加できる
5. **audience**: ingestには**専用のaudience `minerva-audit-ingest`**を使う（2026-09-21に、共有案から変更）。送信元は、ingestへ送るときだけ、この audience でトークンを取得する（`clientcredentials`の`EndpointParams`で`audience`を指定する。既存の`minerva-gateway`用トークンとは別に取得する）。audit-writerの`pkg/tokenverify`は`Audience: minerva-audit-ingest`で検証する。理由: writerは**全ての信頼済みサービスのトークンを受け取る集約先**になる。`minerva-gateway`を共有すると、writerが侵害された場合（RCEなど）に、受け取ったトークンをIAM Adminへ再送して`CreateTrustedRoleBinding`を呼び、任意のProjectのOwnerになれる。専用audienceなら、writerが受け取るトークンは他サービスでは無効になり、逆に他サービス宛のトークンをwriterへ流用することもできない
   - **audienceの許可**: Hydraは、audienceをclientに事前に許可しておく必要がある（`hydralogin.CreateClient`のコメント）。`RegisterTrustedSystemService`のとき、IAM AdminがHydraのclientの許可audienceに`minerva-audit-ingest`を追加し、`RevokeTrustedSystemService`のとき外す。テナントのSAのclientには付けない（claimに加えて、audienceの許可でも、テナントのSAはingestのトークンを取得できない）。Hydraの更新は、レジストリの更新の後に行う。失敗しても安全側に倒れる（登録時に失敗したら、送信元はingest用トークンを取得できず、再登録で復旧する。剥奪時に失敗しても、claimがなくなるためwriterが拒否する）
   - ADR-0034の「単一固定audience」（`minerva-gateway`）には、**ingestのみの例外**を設ける。他の全サービスは従来どおり`minerva-gateway`で、ADR-0034 Alternative 3の判断（MCP専用audienceは見送り）は変えない。専用audienceが要るのは、信頼済みSAのトークンの集約先になるという、ingest固有の理由による
6. **接続**: 送信元は、writerへ直接接続する（Traefik経由にしない）。既存の`pkg/authz`が、Node Agentのローカルソケットへ直接接続するのと同じ位置付け
7. **監査対象外**: ForwardAuthの認証判定（成功・失敗とも）は、監査ログの対象にしない。リクエストごとの成功はノイズで、失敗（401）はProjectに紐づかず、テナントに見せる先がない。不正アクセスの検知は、メトリクスと`slog`で行う。ログイン成功・SAのトークン発行を対象にするかは、設計書7章の「監査対象イベントの洗い出し」で決める

## Alternatives Considered

### Alternative 1: 送信元の識別を静的な対応表（SA ID → `source_service`）で行う
- **Pros**: ADR-0049に依存しない。proto変更もない
- **Cons**: SA IDは環境ごとに異なる（UUID）。環境ごとの設定・配布が要る。信頼済みSAのレジストリ（`service_name`を持つ）と情報が二重になる
- **Why not**: claimなら対応表が不要で、信頼の元がレジストリの1か所に集約される

### Alternative 2: リクエストごとに`IsTrustedSystemService`をIAM Authzへ問い合わせる
- **Pros**: 剥奪が即時に効く
- **Cons**: 戻り値が真偽値のみで、`source_service`を決められない。リクエストごとにIAM依存とホップが増える。ADR-0048の「記録がIAMの可用性に依存しない」に反する
- **Why not**: ADR-0049のclaimで、依存なしに、名前まで得られる

### Alternative 3: 送信元が信頼済みSAであることを検証せず、有効なトークンなら受け付ける
- **Pros**: 最も単純
- **Cons**: テナントのSAが、有効なトークンで任意のProjectへ偽イベントを注入できる
- **Why not**: 認可が全くないのと同じで、テナントの監査証跡の信頼性が損なわれる

### Alternative 6: ingestも既存のaudience（`minerva-gateway`）を共有する
- **Pros**: 追加の作業がない。ADR-0034の単一audience設計と完全に一貫する
- **Cons**: writerが全ての信頼済みサービスのトークンの集約先になる。writerが侵害されると、受け取ったトークンをIAM Adminへ再送して、任意のProjectのOwnerになれる（Decision 5）。本来最小権限であるべきコンポーネントが、最も強い権限へ到達できる経路を持つ
- **Why not**: コストが小さい（トークン取得が10分に1回増える）のに対し、リスクが大きい。当初は「他サービス宛のトークンを流用されても、侵害されうる主体は信頼済みSAに限られる」として許容したが、これは**ingestへ流入するトークン**の観点のみで、writerから**流出する**トークンの観点を見落としていた

### Alternative 4: mTLS（SPIFFE/SPIRE、内部CA）
- **Pros**: 通信路レベルでピアを識別できる。トークンの平文盗聴に強い
- **Cons**: サービスメッシュ・CA基盤が未決で実装がゼロ。Phase 1がブロックされる
- **Why not**: ADR-0049 Alternative 3と同じ。メッシュ導入後は、claimとの併用または置き換えを再検討する

### Alternative 5: Kubernetesのprojected ServiceAccount token
- **Pros**: 秘密情報を配布せずに済む。kubeletが自動でローテーションする
- **Cons**: ローカル開発にKubernetesがない。既存のSAモデル（Hydra）と別系統の識別になり、`source_service`の決め方が二重になる
- **Why not**: 既存の識別基盤（Hydra）と統一するほうが、運用と実装が単純

## Consequences

### Positive
- 新しい認証情報の保管・ローテーションが発生しない。既存のSAをそのまま使う（`client_secret`のローテーションは既存の`RotateServiceAccountSecret`）。control-plane-architecture.md 234行目の外部クレデンシャル保管の未決事項から、ingestは切り離される
- ingestの認証・認可にIAMへの問い合わせがなく、記録がIAMの可用性に依存しない（Hydraは、トークン取得のときだけ必要）
- 送信元の追加は、Operatorがレジストリに登録するだけで済み、writerの設定変更が要らない

### Negative
- **送信元が2種類のトークンを取得する**（`minerva-gateway`用と`minerva-audit-ingest`用）。`pkg/auditlog`が2つ目のトークンソースを持つ。取得は10分に1回程度で、負荷は小さい
- **ADR-0034の単一audienceに、ingestのみの例外が入る**（Decision 5）。`RegisterTrustedSystemService`/`RevokeTrustedSystemService`が、Hydraのclientの許可audienceを更新する処理を持つ
- **ADR-0049の実装に依存する**。claim付与と`tokenverify`拡張が終わるまで、ingestの認可は実装できない
- **信頼済みSAの剥奪が最大約10分遅れる**（ADR-0049 Decision 6）。監査ログの記録経路としては許容する
- **トークンが平文gRPCを流れる**。これは既存の全サービス間通信に共通する問題で、プラットフォーム全体のTLS化（メッシュ決定）で解消する。ingest単体では解決しない。ただし**監査ログでは他のRPCより影響が重い**（2026-09-21追記、レビュー指摘による）: 経路上でトークンを取得できる相手は任意の`project_id`・`actor_id`・`action`のイベントを注入でき、偽の証跡が「正」として保存される。他のRPCなら「不正な操作が1回通る」で済むが、ここでは事後に本物と区別できず、[ADR-0044](0044-audit-log-storage-strategy.md)「Tamper Resistance」の仕組み（DBユーザー分離、Object Lock、署名付きマニフェスト）は**いずれもこの脅威に効かない**（同ADRの脅威モデルの表に行を追加した）。当面の緩和は、ingestエンドポイントを外部に公開しないこと、KubernetesのNetworkPolicyで送信元を制限すること、`source_service`による事後の絞り込みにとどまる
- プレフィックス照合を行わないため、侵害された信頼済みサービスが、自身の名前のまま任意の`project_id`・`action`を書ける

### Risks
- **専用audienceの運用**: Decision 5のとおり。Hydraが許可外のaudienceのトークン取得を拒否すること（`hydralogin.CreateClient`のコメントが前提としている挙動）と、`minerva-gateway`のトークンがwriterで、`minerva-audit-ingest`のトークンがIAM Adminで、それぞれ拒否されることを、実際のHydraのe2eで確認する
- **Hydra障害時**: キャッシュ済みのトークンとJWKSがTTL（10分）の間は有効。それ以降は送信元が新しいトークンを取得できず、送信元のキューに溜まる。設計書6章の欠落経路(c)の範囲
- **ホットパスの検証コスト**: RS256の署名検証がバッチごとに走る。バッチ化（ADR-0048）で1リクエストあたりのイベント数が多いため、影響は小さい見込みだが、Phase 2のベンチマークで確認する。必要なら`jti`ごとに検証結果を`exp`までキャッシュする

## Related

- [ADR-0048](0048-audit-log-ingest-without-broker.md): 本ADRで、送信元の認証方式が決まる
- [ADR-0049](0049-platform-status-via-access-token-claims.md): 本ADRが使うclaimとその実装方式
- [ADR-0025](0025-trusted-system-service-role-binding-registry.md): 信頼済みSAのレジストリ
- [audit-log-design.md](../design/audit-log-design.md) 3.1章・7章
