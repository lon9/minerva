# ADR-0137: ストアごとのRPO / RTOを表で定め、バックアップはクラスタ外の別の障害ドメインにも置く

**Date**: 2026-11-19
**Status**: accepted
**Deciders**: lon9

> 2026-11-20 に `accepted`（DES-05、ユーザー承認）。数値は目標で、TST-04 の実測で見直す。

## Context

復旧の目標値（RPO / RTO）が、どの文書にも無い。Database Serviceだけが「PITR 7日、26時間バックアップが無ければ検知」という局所の値を持つ（ADR-0118）。一方、レビュー（REL-001、REL-002）は次を指摘した。

- Platform Postgres（IAM、Hydra、Project ほか全メタデータ）のバックアップは `backup.enabled: false` が既定で、復旧手順も訓練も無い。
- バックアップの保存先がPlatformのSeaweedFS（既定は複製なし）で、本体と同じ障害ドメインにある。SeaweedFSを失うと、Platform Postgresとテナント DBの全バックアップも同時に失う。
- SeaweedFSのfilerメタデータを外部Postgresへ出すと（OPS-01）、「SeaweedFSが戻らないとPostgresを復元できず、Postgresが戻らないとSeaweedFSが立たない」循環ができる。
- etcdは手動のスナップショットと、スクラッチetcdへの読み戻しだけ。保存先と頻度は「インフラ所有者の責任」。

minervaは初回リリース前で、運用規模は小さい。使用リソースを最小にする方針（技術選定基準）と、障害ドメインを分ける要請の両方を満たす値にする。

## Decision

### 1. 保存先の方針（D-5）

- **一次の保存先は、クラスタ内のオブジェクトストレージ（SeaweedFS）にしてよい。ただし、必ずクラスタ外のオブジェクトストレージへ複製する**（D-5の (b)＋(c)）。復旧の速さは一次で、全損への耐性は複製で得る。
- **Platform Postgres、filerメタデータ用のPostgres、etcdのバックアップは、複製ではなくクラスタ外へ直接書く。** これらはSeaweedFSの復旧より先に戻す必要があり（上の循環）、保存先の資格情報は静的キーにする（STSはIAMとHydraが要るため）。
- クラスタ外の保存先には、**オブジェクトロック（または同等の書き込み後の削除不能）** を有効にする。クラスタ内の資格情報を奪われても、複製先の履歴は消せない。ADR-0118で「DELETEを分離しない」ことにした残余は、ここで受ける。
- 保存先の製品はこの決定の範囲外。S3互換APIであること、別のアカウント（または別の組織）の資格情報で書けることだけを要件にする。

### 2. ストアごとの目標

| ストア | 保持するもの | RPO | RTO | 方式 | 保存先 | 保持 |
|---|---|---|---|---|---|---|
| Platform Postgres | IAM、Hydra、Project、Organization、通知、Routing、PubSub定義、Metering、AI、Secret（暗号文）、監査メタデータ | 5分 | 2時間 | WALの連続アーカイブ（`archive_timeout` 5分）＋日次ベースバックアップ。PITR | クラスタ外へ直接 | 14日 |
| etcd（Platformとワークロードの各クラスタ） | CRD、config Secret、Bucket CRD、CNPGのCluster定義、Secret | 1時間 | 2時間 | 1時間ごとの `etcdctl snapshot save`（CronJob） | クラスタ外へ直接 | 7日 |
| テナントDB（CNPG、Databaseごと） | テナントのデータ | 5分（HAなしのプランはWALの最終アーカイブまで） | 4時間（容量による。1GB級で1時間以内を目標） | ADR-0118のとおり（WAL＋ベースバックアップ、復元は常に新しいDatabase） | SeaweedFSの `sys-database-backups` ＋ クラスタ外へ日次で複製 | 7日（複製先は14日） |
| SeaweedFS（テナントのオブジェクト） | Bucketの中身 | 単一ボリューム障害は0（`defaultReplication` 001以上）。クラスタ全損は**保護しない** | 単一ボリューム障害は自動（再複製）。全損は復旧しない | 複製のみ。テナントのオブジェクトのクラスタ外バックアップは提供しない | — | — |
| SeaweedFS（filerメタデータ） | バケット索引 | 5分（`archive_timeout` 5分） | 2時間 | 専用のPostgres `seaweedfs-meta`（OPS-01）。WALの連続アーカイブ＋日次ベースバックアップ。PITR | クラスタ外へ直接（2026-12-24に訂正。以前は「Platform Postgresのバックアップに含まれる」としていたが、書き込みの負荷を分けるため別のクラスタに置く） | 14日 |
| zot（イメージのblob） | コンテナイメージ | 保護しない | 再ビルドで復元 | S3のblobとメタデータはSeaweedFSの複製に従う。全損時はBuildから再生成 | — | — |
| ClickHouse（監査のホット層） | 直近の監査イベント | 24時間 | 8時間 | Project単位のアーカイブ（署名つきマニフェスト、`verify-archive`）。2レプリカ | SeaweedFSのアーカイブバケット ＋ クラスタ外へ日次で複製 | ADR-0044・ADR-0051の保持クラスに従う |
| Platform NATS | PROJECT_STATE、PROJECT_SERVICES | なし（project-adminがPostgresから再発行） | 30分 | バックアップなし | — | — |
| テナントNATS | テナントのメッセージ | なし（メッセージはバックアップしない。at-least-onceの再送に任せる） | 30分（定義はPostgresから再適用） | operatorの鍵Secretは下の「鍵」に含める | — | — |
| Prometheus（課金の一次データを含む） | メトリクス | 24時間（Meteringは確定後の補正を行わない。DES-12） | 再起動のみ | バックアップなし。Meteringの確定値はPlatform Postgresに入る | — | — |
| 鍵（暗号鍵、NATS operator鍵、CNPG資格情報） | `IAM_ADMIN_SECRET_ENCRYPTION_KEY_REF`、`SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF`（失うと全テナントのSecretの値が失われる。バックアップの保持期間中は旧鍵も残す）、operator鍵、Hydraのクライアント | 変更の都度 | 2時間 | Secretを失うと暗号化済みIdP資格情報が復号できない。etcdのスナップショットに加え、**クラスタ外の鍵管理（運用者の保管）に写しを置く** | クラスタ外 | 最新と1世代前 |

### 3. 復旧の順序

1. クラスタ外の保存先に到達できることを確かめる。
2. 鍵（Secret）を戻す。
3. Platformのetcdを戻す（CRD、CNPGのCluster定義）。
4. Platform Postgresを、クラスタ外のバックアップからPITRで戻す。
5. filerメタデータ用のPostgresを、クラスタ外のバックアップから戻す。その後にSeaweedFSを立て、複製から一次のバックアップ（`sys-database-backups` など）を戻す。
6. ワークロードクラスタのetcdを戻し、テナントDBはAPI経由で新しいDatabaseとして復元する。

SeaweedFSが先でも、Postgresが先でも循環しない順序は、Platform Postgresのバックアップをクラスタ外へ直接書くことで成立する（Decision 1）。

### 4. 検証

- 各行は **TST-04（バックアップからの復元を1回通す）** で、Platform Postgres、etcd、テナントDBの3つを少なくとも1回復元し、実測のRTOを本書に書き戻す。
- バックアップの鮮度は、既存の `BackupStale`（26時間）をPlatform Postgresとetcdにも足す（OPS-04）。
- 複製の健全性（最後に複製できた時刻）をメトリクスにし、複製先が24時間更新されなければアラートを出す。

**実測（2026-12-26、Vultrの8 CPUのサーバー3台を同時に失った訓練。R-05、R-07）**: 喪失からの経過時間。

| 対象 | 目標 | 実測 |
|---|---|---|
| etcd（3台が `Ready`、イメージの認証まで） | 2時間 | 7分 |
| Platform Postgresと、filerメタデータ用のPostgres | 2時間 | 10分 |
| ログイン、コンソール、レジストリ | — | 16分 |
| テナントDB 2つ | 4時間 | 18分（復元だけなら2分20秒） |
| アプリの作り直しと公開 | — | 23分 |

データは少ない（テナントDBは1つ約20MB）。大きなデータベースでは、バックアップの取り出しの分だけ長くなる。手順を知る人が、すぐに始めた時の値でもある。直前にバックアップを取り直したので、RPOは測っていない。手順は[Runbook](../guides/runbook/incidents-and-recovery.md)の「The whole cluster lost」にある。

## Alternatives Considered

### Alternative 1: すべてのバックアップをクラスタ外へ直接書く
- **Pros**: 保存先が1つで、循環が起きない。
- **Cons**: テナントDBのバックアップは数が多く、外部への帯域と費用が増える。復元もクラスタ外から読むため遅い。
- **Why not**: 復旧の速さを一次（クラスタ内）で得て、複製で全損に備える方が、省リソース方針に合う。Platform Postgresとetcdだけは循環を避けるために直接書く。

### Alternative 2: SeaweedFSだけを保存先にする（現状）
- **Pros**: 追加の外部依存と費用が要らない。
- **Cons**: SeaweedFSを失うと全バックアップを失う（REL-001）。filerメタデータを外部Postgresへ出すと循環する。
- **Why not**: 開発用に限る。本番の構成にしない。

### Alternative 3: RPO / RTOを決めず、運用者の判断に任せる
- **Pros**: 決める手間が要らない。
- **Cons**: 復元訓練の合格基準も、アラートの閾値も決まらない。
- **Why not**: レビュー（REQ-1）が、定義の欠落そのものを指摘している。

## Consequences

### Positive
- 復元訓練（TST-04）とRunbook（DOC-02）に、合否の基準ができる。
- 保存先の障害ドメインが分かれ、SeaweedFSの全損でもPlatform Postgresとetcdは戻る。
- 「保護しないもの」（テナントのオブジェクトの全損、イメージ、Prometheus）が明示され、利用者向けの注意（DOC-04）に書ける。

### Negative
- クラスタ外のオブジェクトストレージという外部依存と費用が増える。
- オブジェクトロックのある保存先では、誤って書いたバックアップも保持期間のあいだ消せない。
- 数値は叩き台で、実測（TST-04）で見直しが要る。

### Risks
- クラスタ外の資格情報を静的キーで持つ（STSを使えない）。キーはSecretに置くため、etcdのバックアップと鍵の写しに含まれる。ローテーションの手順をRunbookに書く（DOC-02）。
- RTOの実測は、少ないデータでの1回だけ（Decision 4）。本番のデータ量での値は、増えた時に測り直す。
- 複製の遅延が長いと、クラスタ全損時のRPOがテナントDBで日次（24時間）まで延びる。上のRPOはクラスタ内の障害に対する値で、クラスタ全損時のテナントDBは24時間になる。

## References

- ADR-0118（DBバックアップ、DELETEは分離しない）、ADR-0044・ADR-0051（監査ログの保存とアーカイブ）、ADR-0082（CRDの正本と運用）
- 信頼性レビューのREL-001、REL-002、未決事項のREQ-1、D-5（レビュー報告は公開リポジトリに含めない）
- TODO: DES-05、OPS-01〜03、TST-04、DOC-02、OPS-04
