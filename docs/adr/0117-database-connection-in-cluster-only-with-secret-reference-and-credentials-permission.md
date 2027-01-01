# ADR-0117: Databaseへの接続はv1ではクラスタ内に限り、資格情報はSecret参照で注入し、平文取得は専用権限にする

**Date**: 2026-10-17
**Status**: accepted
**Deciders**: lon9

Phase 0のスパイク（[結果](../spikes/database-service-spike-results.md) D1・D6・D7）と、Phase 1の実装で分かった事実を反映して`accepted`にした。

## Context

テナントが`Database`（[ADR-0116](./0116-database-service-cloudnativepg-dedicated-postgres-per-database-crd.md)）へ接続する経路と、資格情報の渡し方を決める必要がある。選択肢は、同じEnvironmentのApplication/Functionからのクラスタ内接続、開発者のローカルからの外部接続、資格情報を環境変数に載せる方法の3つ。Postgresを公開インターネットに直接出すとスキャン・総当たりの標的になる。外部公開はTCPのSNIパススルー（PubSubのスパイク16と同種の検証が必要）を要する。

## Decision

1. **v1はクラスタ内接続のみ**。`Database`は同一Environment Namespace内の`<name>-rw`ServiceのClusterIP 5432だけで受ける。NetworkPolicyは既定拒否のまま、他Environment・他Projectからは届かない。同一Namespaceからの5432は、Environment Namespaceの既存規則`allow-same-namespace`（[ADR-0081](./0081-tenant-runtime-pod-isolation-gvisor-pss-networkpolicy-quota.md)）がすでに許すため、Databaseごとの許可規則は足さず、足すのはCNPGの動作に要る分（operatorからインスタンスマネージャの8000へのingress、インスタンスマネージャからkube-apiserverへのegress）だけにする。Namespace内の特定ワークロードに絞る場合は、`allow-same-namespace`自体を狭める別の決定が要る。外部（ローカルのpsql等）からの接続は後続フェーズ（Phase 6）で別ADRとし、v1では`minerva database connect`のようなトンネルも提供しない。
2. **TLSを必須**にする。CNPGのクラスタCAで発行したサーバー証明書で`sslmode=verify-full`相当を既定とし、CA証明書を`GetConnectionInfo`で返す。平文接続は、CNPG既定の`pg_hba`が平文を許す規則で終わるため、先頭に`hostnossl all all all reject`を足して拒否する（実測D6: `sslmode=disable`は拒否され、`verify-full`は`<cluster>-rw`と`<cluster>-rw.<ns>.svc`の両方で通る。配るCAは`<cluster>-ca`の`ca.crt`）。
3. **資格情報はSecret参照で注入する**。CNPGが作るアプリ用Secret（`<name>-app`）の値を、ApplicationとFunctionのPodへ`secretKeyRef`として渡す。コントロールプレーンのAPI・DB・ログ・CRD specにパスワードを平文で保存しない。Config/Secretsの値の出どころに`database_ref`（database名とキー: `uri`/`host`/`port`/`dbname`/`user`/`password`/`ca.crt`）を加える設計とし、詳細は[database-service-design.md](../design/database-service-design.md) 6章。
4. **権限を分ける**。接続情報のうち、パスワードを含まないもの（ホスト・ポート・DB名・ユーザー名・CA）は`database.get`で返す。パスワードの平文取得は`database.credentials.read`だけが許し、呼び出しごとに監査ログへ記録する（`database.credentials.read`イベント）。Web ConsoleはパスワードをUIに表示せず、「コピー」操作時にだけこのRPCを呼ぶ。
5. **ローテーション**: `RotateDatabaseCredentials`で所有者ロールのパスワードを再生成する（CNPGのSecretを更新）。Podへ注入済みの値は、再デプロイ（Release再作成）で更新される。自動ローテーションはv1では行わない。

## Alternatives Considered

### Alternative 1: v1から外部公開（Traefik IngressRouteTCP＋SNI）
- **Pros**: ローカル開発・マイグレーション実行・BIツールが使える。
- **Cons**: 攻撃面が増える。PubSub同様、SNIパススルーとPROXY protocol・TLS証明書・IP許可リストの検証が先に要る。
- **Why not**: 先にクラスタ内で成立させる。外部接続の需要が確認できてからスパイクで経路を選ぶ。

### Alternative 2: パスワードをコントロールプレーンのDBに保存して環境変数へ展開
- **Pros**: 単純。
- **Cons**: 秘密情報を保存・ログ・監査に広げる。Config/Secretsは「K8s Secretを正とする」方針（[ADR-0078](./0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)）と合わない。
- **Why not**: Secret参照なら平文がAPIの外に出ない。

### Alternative 3: IAM（Workload Identity）でDBに認証する
- **Pros**: パスワード不要。
- **Cons**: Postgresはトークン検証を標準で持たない。拡張・プロキシの追加が要る。
- **Why not**: v1の複雑さに見合わない。後続で検討する。

## Consequences

### Positive
- パスワードがAPI・DB・ログに平文で出ない。取得の監査点が1か所（`database.credentials.read`）に集約される。
- 攻撃面がクラスタ内に閉じる。

### Negative
- ローカルから直接つなげない。マイグレーションはApplication/Functionの起動時またはJobとして実行する必要がある。
- ローテーションが再デプロイを要する。

### Risks
- **NetworkPolicyの粒度**: 隔離の単位はNamespace（Environment）で、同一Environment内ならどのPodからも5432に届く。Environment Namespaceにはテナントのワークロードしか置かない前提（Buildは別）で成立する。ここに別の種類のPodを置くときは見直す。
- **Namespaceの既定規則との相互作用**（実装で判明、未検証）: Environment Namespaceの`default-deny`は、operatorからインスタンスマネージャへの8000と、インスタンスマネージャからkube-apiserverへの通信も塞ぐ。前者はDatabaseごとのNetworkPolicyで許す。後者は`PLATFORM_DATABASE_APISERVER_CIDRS`のipBlockで許すが、Ciliumでの実クラスタ検証はまだで、`Cluster`のstatusが更新されなければここを疑う。
- **Environment ResourceQuota**: `persistentvolumeclaims`が`0`（v1は永続ボリュームなし）のままでは、DBのPVCが作れない。Phase 2のクォータ設計でDB分を加算する。
- **PVC拡張・接続枯渇**: ADR-0116 Risksのとおり。
- **Config/Secretsへの`database_ref`追加**: 値の出どころの追加はConfigRevisionのCRD/検証に影響する。Phase 3で`config-admin`側の変更範囲を確定する。
