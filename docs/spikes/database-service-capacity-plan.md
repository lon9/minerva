# Database Service 容量計画（暫定）

[database-service-implementation-todo.md](../todo/database-service-implementation-todo.md) Phase 6の容量計画。入力は[スパイク結果](./database-service-spike-results.md)のD2・D10（devのkind、11GBのWSL2ホスト）で、**本番相当のノードでの再測定は未実施**。ここにある「目標」は提案であり、決定ではない。決まったら本書とADR-0097（クォータと容量）を更新する。

## 1. 1 Databaseあたりの消費

| 資源 | 値 | 根拠 |
|---|---|---|
| Pod | 1（HAは3） | 1インスタンス1 Pod。Barmanのサイドカーはネイティブサイドカーで同じPodに入る（D5罠3） |
| PVC | 1（HAは3） | インスタンスごと |
| メモリ requests（`db.nano`/`small`/`medium`） | 256Mi / 1Gi / 4Gi（インスタンスあたり） | 設計書4章。request = limit |
| メモリ実使用（`db.nano`、アイドル） | 53〜67MiB | D2（53MiB）、D10（平均67MiB） |
| etcd | 約180KiB（単一インスタンス） | D10。HAは未測定（Pod・PVCが3倍になるので、その分は増える） |
| operatorのメモリ | 57MiB（20個時点） | D10。informerはCluster・Pod・Secret・PVCを持つので個数に比例して増える。個数ごとの値は未測定 |

## 2. 規模ごとの見積り（`db.nano`・単一インスタンスのみ）

| 稼働中Database | メモリ requests | Pod数 | etcd | 必要ノード数（Pod数 110/ノード） | 必要ノード数（allocatable 28GiB/ノード） |
|---|---|---|---|---|---|
| 100 | 25GiB | 100 | 18MiB | 1 | 1 |
| 500 | 125GiB | 500 | 90MiB | 5 | 5 |
| 1,000 | 250GiB | 1,000 | 180MiB | 10 | 9 |
| 2,000 | 500GiB | 2,000 | 360MiB | 19 | 18 |

- etcdは律速にならない（ADR-0097の70%閾値＝約5.6GiBに対し、2,000個で360MiB）。**律速はメモリrequestsとPod数**で、Applicationと同じワークロードクラスタに同居するとApplicationのPod数・メモリを食い合う。
- **requests = limit のため、アイドルの`db.nano`は確保量（256Mi）の約1/4しか使わない**。ノード数を減らす余地は、nanoのrequestsを下げる（例: 128Mi requests / 256Mi limit。D10はこの形で20個がOOMなしに動いた）ことだが、ページキャッシュを失う代わりに詰め込める。これはプランの再定義なので、本番相当の負荷で測ってから決める。
- HA（3インスタンス）は上表の3倍のPod・メモリ・PVCを使う。`DATABASE_ADMIN_MAX_HIGH_AVAILABILITY`（既定3個/Project）で抑える。

## 3. 提案と決定

2026-10-18に次を決定した: ①1クラスタ1,000 Database（`db.nano`換算）を暫定目標としApplicationと同居させる、②`ReserveQuota`の単位はプラン×instancesの重み付け（`db.nano`=1、small/mediumはメモリ比、HAはinstances倍。係数は実測後に確定）、③`db.nano`のrequests引き下げは実測（pgbench p99）してから判断する。共有Postgresプランは実測後。以下は元の提案。

1. **Databaseは専用のワークロードクラスタに分けず、まずApplicationと同居させる**。ただし`ReserveQuota`の単位（実装済み: nano=1・small=4・medium=16、HAは3倍。係数は暫定）を、ApplicationのPod数・メモリと同じ物差しに直す必要がある（todo Phase 2のクォータの仮置き問題）。
2. **1クラスタあたりの目標は 1,000 Database（`db.nano`換算）を暫定値**にする。理由: メモリ約250GiB・Pod 1,000で、ApplicationのPod数（ADR-0097: HA 2レプリカで約10万Pod）に対して1%、etcdは約180MiB。ノード数が現実的な範囲（約10ノード）に収まる。
3. 目標に達したクラスタには新規のDatabaseを配置しない（Applicationの50,000と同じfill-first）。クラスタの充足は、Project Serviceが数えるクォータ単位で判断する。
4. **共有Postgresプラン**（ADR-0116 Alternative 1）は、2の目標を超えるProjectが多いと分かってから足す。足す根拠はD10の線形外挿（1,000個でアイドル約67GiB）で、本番相当のノードで1,000個を立てて再測定する。

## 4. 未測定・次にやること

- 本番相当のノードで、`db.nano`を500〜1,000個立てたときの、operatorのメモリ・reconcile遅延・apiserverのwatch負荷（D10は20個まで）。
- HA（3インスタンス）のetcd使用量とPod起動時間。
- nanoのrequestsを下げた場合のページキャッシュ起因の遅延（`pgbench`のp99）。
- Barman Cloudの同時バックアップ数に対するプラグインのメモリと、`sys-database-backups`への書き込み量（Storage Serviceの容量計画に入力する）。
- 上記の結果を受けた目標値の確定（本書とADR-0097の更新）。
