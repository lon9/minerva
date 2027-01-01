# ADR-0149: Storageを別クラスタに置く構成は、Traefik＋サーバーTLSの入り口、VolumeSnapshot、federation、共通の向き先値で作る

**Date**: 2026-12-05
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0148](0148-storage-cells-assign-each-bucket-to-one-of-several-seaweedfs.md) はセル（SeaweedFS 1式）を置き場所に依らず扱う。その1つ（`default`）をPlatformと別のクラスタに置く構成（[設計](../design/storage-cluster-separation-design.md)）は、2026-12-05のスパイクで設定値の変更だけで動くと確認した。実装にあたり、入り口・TLS・バックアップ・監視・向き先の置き場所を決める必要があった（設計6章 D1〜D5）。

## Decision

1. **入り口はStorageクラスタにもTraefikを置く（D1）。** PlatformとTLS・ルーティングの仕組みが揃い、セル別ホストにも拡張しやすい。
2. **クラスタ間はサーバーTLSのみ（D2）。** 認証はSigV4/STSが担う。到達元はNetworkPolicy（入り口のPodからの8333のみ）と入り口で絞る。mTLSは使わない。
3. **filer PVCのバックアップはVolumeSnapshot（D3）。** 追加コンポーネントが最小。オブジェクト本体の複製（[ADR-0137](0137-per-store-rpo-rto-and-backup-destinations.md)）とは別で、filerのメタデータ復旧用。
4. **監視はfederation（D4）。** Storageクラスタ内のPrometheusが警告を評価・送信し、Platformが`/federate`で取り込む。Platformが止まっていても警告が届く。
5. **向き先はHelmの`global.storage.internalS3Endpoint`を各チャートが読む（D5）。** 個別のendpoint指定は上書き用に残す。切り替えの設定変更が1か所になる。

## Alternatives Considered

### mTLS（D2）
- **Pros**: 到達元を暗号的に絞れる。
- **Cons**: 証明書の発行・更新の運用が増える。SigV4/STSが認証を担うので得られるものが小さい。
- **Why not**: サーバーTLS＋NetworkPolicyで足りる。

### filer.meta.backup / filer.sync（D3）、remote_write（D4）
- **Cons**: 追加のプロセスや常時の転送が要る。remote_writeはPlatform停止時に警告が出せない。
- **Why not**: VolumeSnapshotとfederationのほうが構成要素が少ない。

## Consequences

### Positive
- 分離への切り替えがvaluesの変更で済み、同居の既定は変わらない。
- Storageクラスタ単独の障害でも、Platformの他の機能は動き続ける（Kindで確認）。

### Negative
- クライアントはStorageの入り口のCAを信頼する必要がある（本番は公開CA。devは平文NodePortに留める）。
- VolumeSnapshotにはsnapshot-controllerとCSIドライバが要る。復元するとスナップショット後の書き込みは失われる。

### Risks
- Storageクラスタの停止中はPostgresのWALアーカイブが滞留する。許容時間はRUNBOOKの式で見積もる。
