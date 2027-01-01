# ADR-0093: zotのS3資格情報は、Pod内のloopback資格情報サイドカーがStorage Platform RPCから取得して供給する

**Date**: 2026-10-01
**Status**: accepted
**Deciders**: lon9

## Context

[ADR-0092](./0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)は、システムバケットの資格情報を固定のアクセスキーではなく`GetSystemBucketCredentials`のSTS一時資格情報（有効期間1時間、`CredentialLifetime`）で配ると決めた。しかしzotへの渡し方が未設計で、現行の`deploy/zot/zot.yaml`はSecret`zot-s3`の静的キーを環境変数で読む暫定方式である。

制約（2026-10-01に確認）:

- zot v2.1.21のS3ドライバはdistribution v3.1.1の`s3-aws`で、aws-sdk-go **v1**を使う。`accesskey`/`secretkey`/`sessiontoken`を設定に書くと`NewStaticCredentials`になり、**更新されない**。環境変数`AWS_*`も起動時に一度読むだけで、期限切れ後に差し替えられない。
- `accesskey`を省略するとSDKのデフォルトチェーンになる。デフォルトチェーンの`AWS_CONTAINER_CREDENTIALS_FULL_URI`（任意で`AWS_CONTAINER_AUTHORIZATION_TOKEN`/`_FILE`）は、期限の5分前（`ExpiryWindow`）に自動で再取得される。ただし**ホストはloopbackかECS/EKSの固定IPに限られ**、それ以外は拒否される（`isAllowedHost`）。
- zotのイメージには`credential_process`で呼べる補助バイナリが無い。

したがってPodの外（registry-adminなど）のHTTPSエンドポイントを直接指すことはできず、zotからloopbackで到達できる供給元が要る。

## Decision

1. **zotのPodにサイドカーを置き、SDKのコンテナ資格情報プロトコルで資格情報を供給する。** zotには`AWS_CONTAINER_CREDENTIALS_FULL_URI=http://127.0.0.1:<port>/credentials`を設定し、`accesskey`/`secretkey`は設定ファイルにも環境変数にも置かない。Secret`zot-s3`は廃止する。
2. **サイドカーは`cmd/registry-s3-credentials`とする。** loopbackのみで待ち受け、`StoragePlatformAdminService.GetSystemBucketCredentials(purpose=blobs, accesses=[read, write, delete])`を呼び、`AccessKeyId`/`SecretAccessKey`/`Token`/`Expiration`のJSON（ECS形式）で返す。削除権限が要るのはzotのGCがblobを消すため。取得した資格情報は期限の手前まで保持し、リクエストごとにStorageを呼ばない。
3. **サイドカーのIDはregistry-adminと同じtrusted system service。** バケットの名前空間は検証済みの`ServiceName`から決まり（ADR-0092 Decision 3）、`service_name`は一意（ADR-0025）なので、別のIDでは`sys-registry-blobs`に届かない。HydraのClient Credentials（`client_id`/`client_secret`）を、registry-adminと同じSecretから読む。
4. **zotへの認可は付けない。** サイドカーはloopbackのみで、同一Pod内のコンテナだけが到達できる。`AWS_CONTAINER_AUTHORIZATION_TOKEN`は使わない。Pod内の他コンテナを信頼境界の内側とみなす（Podのコンテナはzotとサイドカーの2つだけ）。
5. **障害時の振る舞い。** Storageに到達できない間は、保持している資格情報が有効な限りそれを返す。期限切れかつ取得失敗なら`503`を返し、SDKのリトライに任せる。zotのreadiness（`tcpSocket`）には影響させない。起動順の競合を避けるため、サイドカーはK8sのnative sidecar（`initContainers`に`restartPolicy: Always`）として先に起動し、自身のstartup probeを資格情報の初回取得成功とする。
6. **バケットの作成は引き続きregistry-adminが担う。** サイドカーは`EnsureSystemBucket`を呼ばない（Decision 2は資格情報の取得のみ）。

## Alternatives Considered

### Alternative 1: 静的キーをSecretに置く（現行）
- **Pros**: 追加コンポーネントが無い。
- **Cons**: 長寿命の秘密が増え、ローテーションが運用になる。
- **Why not**: ADR-0092 Alternative 3と同じ理由で却下。ただしPhase 0の暫定方式、およびSTSを使えない開発環境の代替としては残す。

### Alternative 2: registry-adminが資格情報をK8s Secretへ定期的に書き込み、zotを再起動する
- **Pros**: サイドカー不要。
- **Cons**: 1時間ごとのzot再起動（アップロード中断）、registry-adminにSecret書き込み権限が必要。
- **Why not**: 環境変数・静的認証は実行中に差し替えられず、中断と権限拡大の両方を招く。

### Alternative 3: registry-adminが資格情報エンドポイントを公開し、zotが`FULL_URI`で取得する
- **Pros**: サイドカー不要。追加の秘密が増えない。
- **Cons**: SDK v1はloopback/ECS/EKSの固定IP以外のホストを拒否するため、そもそも到達できない。
- **Why not**: 実現不可能。

### Alternative 4: `credential_process`で外部コマンドを呼ぶ
- **Pros**: 更新はSDKが行う。
- **Cons**: zotのイメージに補助バイナリ・シェルが無い。自前のイメージにする必要がある。
- **Why not**: 公式イメージから離れる保守コストに見合わない。サイドカーのほうが差分が小さい。

## Consequences

### Positive
- zotに長寿命のS3キーが一切無い。漏洩してもバケット1つ・1時間以内に閉じる。
- 更新はSDKとサイドカーで完結し、zotの再起動が要らない。
- ADR-0092の「固定のアクセスキーは配らない」を、zotでも満たす。

### Negative
- zotのPodにコンテナが1つ増える（常駐、数MiB規模）。
- サイドカーがregistry-adminと同じHydra Client Secretを持つため、シークレットが2か所のPodに渡る。分離するには別のサービス名の登録が要るが、バケット名前空間が`ServiceName`で決まるため現状はできない。
- native sidecarはK8s 1.29以上が前提（本番は満たす想定。開発クラスタ（kind）は要確認）。

### Risks
- **zot 2.1.21が`accesskey`省略時に実際にデフォルトチェーンを使うか**: ソース上はそう読めるが未検証。実zot＋実SeaweedFS STSで、1時間の有効期間をまたいでblobの読み書きが続くことを確認する（検証前は本ADRをproposedのまま維持）。
  - **検証結果（2026-10-01、kind v1.37.0、zot v2.1.21、SeaweedFS 4.48）**: `accesskey`省略＋`AWS_CONTAINER_CREDENTIALS_FULL_URI=http://127.0.0.1:8080/credentials`でzotは資格情報サイドカーから取得し、blobの読み書きができた（サイドカーは使い捨てスタブでSTSを直接呼ぶ。実装版は下の「実装版の結合確認」）。SDKは期限の約5分前に再取得した（15分の有効期間で、期限の5分前に再発行）。SeaweedFSのSTSは`DurationSeconds`が900秒以上でないと拒否するため、本検証は15分の有効期間で行った（既定の1時間でなく、期限をまたぐ挙動は同じ）。zotは資格情報が取れない間（S3に到達できないとき）、リスナーを開かずに起動で止まる。
- **SeaweedFSが返すセッショントークンのSDK互換性**: ADR-0066の既知の互換性バグ（`AssumeRoleWithWebIdentity`）とは別経路だが、`Token`付きで署名したS3リクエストをSeaweedFSが受け付けることを同じ検証で確認する。
  - **検証結果（2026-10-01）**: `Token`付きで署名したS3リクエスト（PutObject/GetObject/マルチパート、zot経由）をSeaweedFSは受け付けた。セッションポリシーの範囲外のバケットへの書き込みは403で拒否された。
- **更新窓の余裕**: SDKは期限の5分前に再取得する。`CredentialLifetime`（1時間）がこの窓より十分長いことを前提とする。短縮する変更が入るとき（5分以下）は更新が常に走る。
- **サイドカー経由の長いアップロード**: 署名はリクエスト開始時に行われるため、有効期限切れ直前に始まった巨大blobのアップロードが途中で失敗しうる。zotのGC・アップロードの再試行で吸収できるかを、大きなblobの実機確認（設計書10章）と同時に見る。
  - **検証結果（2026-10-01）**: 期限（14:59:17）の約30秒前に始めた120MBのアップロード（帯域制限で約50秒）は、期限をまたいで成功し、SHA-256も一致した（SDKが期限の5分前に再取得済みだったため、期限切れ直前の資格情報で署名が失敗する窓は、この条件では現れなかった）。実際にStorageが停止して再取得に失敗する場合は未確認。
  - **zotのGC**: manifest削除後、約30秒でblobは削除されたが、空になったRepositoryの掃除で`invalid checksum digest length`（digestが`sha256:sha256`と解釈される）のエラーがログに出る。blob削除自体は成功する。S3バックエンド（SeaweedFS）でのRepository掃除の問題の可能性があり、要追跡。

### 実装版の結合確認（2026-10-02、kind v1.37.0、zot v2.1.21、SeaweedFS 4.48）

実装版`cmd/registry-s3-credentials`＋実zot＋実SeaweedFS STS＋実storage-admin（ホスト上、Traefik internal entryPoint＋iam-authz経由）＋実Hydraのtrusted token（`service_name=registry`）で確認した。

- **確認できた**: サイドカーはStorageからSTS資格情報（期限1時間）を取得してECS形式で返し、zotはそれでblob（3MB、SHA-256一致）とmanifestの書き込み・読み出しができた。トークン無しは401。
- **Storage停止中**: 保持中の資格情報を返し続け（AccessKeyIdが変わらない）、zotのpull・manifest pushも成功した。Storage停止中にPodを作り直すと、サイドカーのstartup probeが503で失敗し続け、Podは`Init:0/1`のまま止まってzotは起動しない。Storageを再開すると自動で`2/2 Running`に戻った（gRPCの再接続バックオフ込みで約1分）。
- **実クラスタで見つかった不具合**: サイドカーの`STORAGE_PLATFORM_ADMIN_ADDR`にURLを渡すとgRPCターゲットとして解釈できず、最初のRPCで`too many colons in address`になっていた（起動時には検出されない）。`host:port`だけを受け付けて起動時に失敗させるよう修正した。
- **期限をまたぐ更新（2026-10-02確認）**: サイドカーは期限の10分前（取得から約50分後、13:08:46Z、期限14:08:46Z）に資格情報を入れ替えた。更新後のキーでpush/pullでき、旧期限（13:17:48Z）を過ぎてもStorage停止中のまま3MBのpush・pull（SHA-256一致）が成功した。
- **zotのGC（2026-10-02確認、`gcDelay=1m`・`gcInterval=2m`に短縮して実施）**: manifest削除の約3分後、S3上の当該リポジトリ配下（3MBのレイヤー含む）が全て消えた。空リポジトリの掃除では前述の`invalid checksum digest length`（`sha256:sha256`）がGCタスクのエラーとして出るが、blob削除は成功している。
- **Storage停止中に期限が切れた場合（2026-10-02確認）**: サイドカーは`503`を返し、zotは`NoCredentialProviders`でS3に届かない。このときblobのGETはzotが**5xxでなく`404`**で返す（`failed to stat blob`）。Storageを戻すとPodの再起動なしで約20秒で復旧し、blobは再び`200`で読めた。
- **期限をまたぐ大きなblobのアップロード（2026-10-02確認）**: Storageを止めて更新を失敗させ、期限（17:11:24Z）の28秒前から125MBを約55秒かけて送ると、期限の約8秒後にパートのアップロードが`upload part: NoCredentialProviders`で失敗し、zotは`500`を返した（クライアントの再送が必要）。期限をまたがなかった場合（期限の3秒前に完了）は成功した。つまり、**Storage停止中に期限が来る場合に限り**、期限をまたぐ長いアップロードは失敗する。Storageが生きている間は、サイドカーが期限の10分前に更新するためこの窓は現れない。
- **開発環境の注意**: WSL2のDocker Desktopでは、kindのPodからホストへ届くのはIPv4（`tcp4`）で待ち受けるポートだけで、アドレスは`192.168.65.254`（`host.docker.internal`のIPv6は届かない）。Go製サービスは`tcp4`で待ち受けるため届くが、Traefikは`[::]`で待ち受けるため、別ポートのIPv4 TCPプロキシ越しにした。
