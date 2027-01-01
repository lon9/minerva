# ADR-0101: Web ConsoleはS3クライアントとしてバケットのオブジェクトを直接操作し、資格情報は操作ごとに取り直す

**Date**: 2026-10-07
**Status**: accepted
**Deciders**: lon9, Claude
**Amended by**: [ADR-0167](0167-small-objects-are-read-and-written-through-the-storage-service-for-agents.md)（S3クライアントを持たない利用者向けに、256KiBまでのオブジェクトRPCを足す。Consoleの方式は変えない）
**Builds on**: [ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)（STS一時資格情報のブローカー）、[ADR-0072](0072-bucket-as-independent-project-scoped-crd-decoupled-from-environment.md)（セッションポリシーのスコープ）

## Context

Web Consoleには、バケットの作成・削除・復元しかなく、中身（オブジェクト）を確認する手段がなかった。CLIとSDKは、`GetStorageCredentials`でSTS一時資格情報を受け取り、既存のS3クライアント（`aws`・`mc`など）でSeaweedFSへ直接アクセスする前提で、独自のオブジェクト操作は持たない。

ConsoleにオブジェクトのUIを足す方式として、(a) Consoleもその資格情報でSeaweedFSへ直接アクセスするS3クライアントになる、(b) Storage Serviceに`ListObjects`・ダウンロードURL発行などのRPCを足して経由させる、を比べた。実SeaweedFS 4.48に対して、AWS SDK for JS v3から、一覧・取得・アップロード（12MBのマルチパート）・削除（削除マーカー）が動くこと、`read`の資格情報では書き込みが、`write`の資格情報では削除と読み取りが拒否されることを確認した。SeaweedFSのS3ゲートウェイはCORSのプリフライトに応答するが、許可オリジンの既定は`*`（任意のオリジン）だった。

## Decision

1. **ConsoleはCLI・SDKと同じS3クライアントとして、SeaweedFSへ直接アクセスする**。Storage Serviceにオブジェクト用のRPCは足さない。認可とスコープは、既存の`storage.data.read/write/delete`とセッションポリシー（ADR-0066・ADR-0072）に一本化する
2. **資格情報は操作ごとに別々に取る**。一覧とダウンロードは`read`、アップロードは`write`、削除は`delete`だけを要求する。ブラウザのメモリにだけ保持し（`localStorage`などには書かない）、期限の1分前に取り直す。閲覧しているだけのページが、書き込みや削除の権限を持たないようにする
3. **削除は、バージョンを指定しない`DeleteObject`（削除マーカーの追加）だけを提供する**。バージョニングが常に有効なため、データは復元できる。バージョンの完全削除はUIに出さない
4. **ダウンロードは、1分以内に失効する署名付きURLで`Content-Disposition: attachment`を強制する**。オブジェクトの内容（HTML・SVGなど）をConsoleのオリジンで表示しない。ファイル名は、キーによるヘッダー構文の注入を防ぐため無害化する
5. **`GetStorageCredentials`の応答に`s3_endpoint`を足す**。値は、Storage Serviceの設定`STORAGE_ADMIN_PUBLIC_S3_ENDPOINT`（外部のクライアントが到達できるURL）。未設定なら空で、クライアントは自身の設定を使う
6. **S3ゲートウェイはTraefik経由の専用ホスト（例: `s3.<domain>`）で公開する**。SigV4はHostヘッダーを署名に含むため、パスの接頭辞を外す方式やHostの書き換えは使えない。このルーターにはForwardAuthを付けない（S3リクエストはMinerva JWTではなくSigV4で認証される）。レート制限は付け、リクエストのバッファリングはしない。`routers.yml`とは別ファイルに置き、マージでForwardAuthが付かないようにする
7. **CORSの許可オリジンは、SeaweedFSの`-s3.allowedOrigins`でConsoleのオリジン1つに絞る**（既定の`*`を使わない）。NetworkPolicyは、Traefikのポッドから`8333`だけを許可する
8. **ConsoleにはContent-Security-Policyを強制（`Content-Security-Policy`）で入れる**。`script-src 'self'`と、`connect-src`を自身・Hydra・API・S3のオリジンに限る。最初は`Report-Only`で入れ、実ブラウザで違反が無いことを確かめてから強制に切り替えた（2026-11-20）。`connect-src`の追加オリジンはHelmの`config.cspConnectSrcExtra`で渡し、起動時のentrypointがプレーンなhttp(s)オリジンか検査してnginxの設定に書く

9. **STSロールの信頼ポリシーは、Storage Serviceの管理用ID（`arn:aws:iam::000000000000:user/admin`）だけを許可する（`Principal: "*"`にしない）**。S3ゲートウェイはSTSも同じポートで提供するため、ゲートウェイを公開するとSTSも公開される。`Principal: "*"`では、`read`のセッション資格情報で`AssumeRole`をもう一度呼ぶと、セッションポリシーを外した`s3:*`の資格情報が得られ、他テナントを含む全バケットに書き込めることを実SeaweedFS 4.48で確認した。管理用IDに絞ると、管理用IDは引き受けられ、セッション資格情報による再取得は拒否される。`services/storage/seaweedfs`の統合テストと`deploy/helm/seaweedfs/iam_example_test.go`で固定する。既存クラスタは`seaweedfs-s3` Secretの`iam.json`を更新してfilerを再起動する必要がある

## Alternatives Considered

### Alternative 1: Storage ServiceにListObjects/ダウンロードURL発行のRPCを足す
- **Pros**: S3エンドポイントをブラウザに見せずに済む。権限チェックと監査をサービスで一括できる
- **Cons**: 「データプレーンはサービスを経由しない」という既存設計を崩す。RPCの追加とメンテナンスが要る。アップロードでは大きなデータがサービスを通る
- **Why not**: CLI・SDK・アプリが同じ資格情報の経路でS3を使うので、Consoleだけ別の経路にする理由が弱い。省リソース方針にも合わない

### Alternative 2: 閲覧に`read`、書き込みと削除も含む1つの長めの資格情報を使う
- **Pros**: 取得が1回で済む
- **Cons**: XSSで盗まれた時の被害が大きい
- **Why not**: 操作ごとに取り直すコストは小さく、通常時に書き込み・削除権限を持たない利点の方が大きい

### Alternative 3: パスの接頭辞（`/s3/`）でTraefikに通す
- **Pros**: ConsoleとS3を同一オリジンにでき、CORSが要らない
- **Cons**: 接頭辞を外すとSigV4の署名（パス）が一致せず、全リクエストが失敗する
- **Why not**: 専用ホストとCORSで解決する

## Consequences

### Positive
- アプリ・CLI・SDK・Consoleが、同じ資格情報の発行経路とS3を使い、認可の仕組みが一本化される
- Storage Serviceに新しいRPCが要らない。変更は応答に`s3_endpoint`を足すだけ
- 閲覧中に書き込み・削除権限を持たず、削除は常に復元できる

### Negative
- S3ゲートウェイをインターネット側に公開する面が増える
- オブジェクト単位の監査は残らない。残るのは`GetStorageCredentials`の発行（操作の種別付き）だけ
- バージョンの完全削除とバージョン一覧は、Consoleにはまだない

### Risks
- **既存クラスタの信頼ポリシーが`"*"`のまま**: 決定9の変更は`iam.json`の更新とfilerの再起動が要る。更新するまで、S3ゲートウェイを公開してはならない（Traefikの公開ingressを有効にする前に確認する）
- **大きなファイルのアップロードが資格情報の有効期限（15分）を超える**: `write`の資格情報はファイルごとに1回取得し、アップロード中は取り直さないため、それより長いアップロードは途中で失敗する。必要になったら、クライアントの資格情報を取り直すプロバイダーにする
- **アップロードは同名のキーを確認なしで上書きする**: バージョニングが常に有効なので前のバージョンは残る。`write`は上書きを含まない（ADR-0051）という扱いとは、「同名のPutObjectは新バージョンの作成」という点で整合する
- **公開ルートがHTTPのentryPoint（`web`）に載り、レート制限が接続元アドレスで数える**: 署名付きURLはトークンをクエリに含むため、TLSをこのentryPointの手前で終端していることが前提になる。クラウドのロードバランサ配下では、`forwardedHeaders.trustedIPs`と`ipStrategy`を静的設定で合わせないと、全クライアントが1つの制限を共有する（`registry-ingress`も同じ前提）
- **資格情報がブラウザのJSに入るためXSSで読まれうる**: 操作ごとの最小スコープ、15分の有効期限、メモリのみの保持、強制のCSPで緩和する
- **大きなファイルのアップロードがTraefikのタイムアウトで切れる**: 実機では未検証。entryPointの`respondingTimeouts`（静的設定）を上げる必要がある
- **CORSの許可オリジンの設定漏れ**: マニフェストのテストで`-s3.allowedOrigins`が`*`でなく1オリジンであることを固定する
