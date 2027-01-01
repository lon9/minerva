# ADR-0164: 手元のコードは、署名付きURLでビルドのシステムバケットに渡してビルドする

**Date**: 2026-12-14
**Status**: accepted
**Deciders**: リポジトリ所有者（署名付きURLの方式の選択）

## Context

手元のコードをビルドに渡す方法は、gitに置くか、インライン（16ファイル・64KiB、Functionだけ。[ADR-0114](0114-function-inline-source-in-build-crd-edited-from-web-console.md)）しか無かった。`BuildSource.tarball_object_ref`はAPIにあったが、Build Podが対応していなかった。MCPの引数にアーカイブを入れると、会話に全内容が残り大きさも足りない。

## Decision

`BuildService.CreateSourceUpload(project_id, size_bytes, sha256)`が、ビルドのシステムバケット`sys-build-sources`（[ADR-0092](0092-system-buckets-created-via-storage-platform-rpc-namespaced-by-caller.md)）への署名付き`PUT`のURLと参照を返す。利用者は`.tar.gz`をURLへ送り、参照を`source.tarball_object_ref`に指定する。

| 項目 | 決定 |
|---|---|
| 参照 | `<アップロードID>.<sha256>`。オブジェクトのキーは`sources/<project_id>/<参照>.tar.gz`で、`project_id`は呼び出しでは権限を確かめた値、Build Podの取得では**Buildのラベル**から取る。参照は`/`を含められないので、他のProjectのアップロードは指せない |
| 権限 | `build.builds.write`（ビルドを始める権限。アップロードの用途はそれだけ） |
| 大きさ | 圧縮後64MiB、展開後512MiB。`Content-Length`を署名するので、宣言と違う大きさの`PUT`は拒否される |
| 内容 | Build Podが取得後にSHA-256を確かめる。URLを見た者が中身を差し替えても、ビルドされない |
| 期限 | `PUT`は15分、`GET`は1時間（署名に使う一時資格情報の寿命が上限）。オブジェクトは1日で削除する |
| 取得 | Build Podの最初の`fetch`コンテナが、URLを持つSecretを読んで取得・検証・展開する。ビルドのステップはSecretを参照しない。取得が終わればSecretを消す |
| 経路 | URLはストレージセルの公開S3エンドポイントで署名する。Build Podは、Traefikを経由して取得する。`BUILD_CONTROLLER_SOURCE_FETCH_URL`を設定すると、その宛先に接続して`Host`に公開名を送る（新しい外向き通信は開けない） |
| CLI | `builds trigger --upload-dir`と`functions deploy --upload-dir`。`.git`、`node_modules`、`.env*`は送らない。シンボリックリンクはエラー |

`GetSystemBucketCredentials`は、セルの公開S3エンドポイントも返すようにした。

## Alternatives Considered

### Alternative 1: 要求の本文にアーカイブを入れる
- **Why not**: MCPでは全内容が会話に入る。Buildは独自のDBを持たず、CRDに入る大きさは1MiB程度。

### Alternative 2: Projectのバケットに利用者が置く
- **Pros**: 保存量が利用者のクォータに入る。
- **Why not**: バケットの作成と資格情報の扱いが利用者側に増え、ビルドに別のバケットを読む権限が要る。

### Alternative 3: Build Podにストレージへの直接の通信を開ける
- **Why not**: Build Podは利用者の`RUN`を実行するので、ストレージを閉じたままにする（[ADR-0070](0070-build-execution-pod-sandbox-mandatory-gvisor.md)）。Traefik経由の公開経路で足りた。

## Consequences

### Positive
- gitに置かずに、手元のコードやエージェントが書いたコードをビルドできる。

### Negative
- **何が開くか。** アップロードのURLを持つ者は、15分の間、そのオブジェクト1つに宣言した大きさのデータを置ける。MCPで使うとURLは会話に残る。内容の差し替えはハッシュの確認で失敗になる（ビルドは失敗する）。
- **安全に使える条件。** URLをログや共有の場所に出さない。秘密を含むファイルを送らない（`.env*`以外は見分けない）。
- **最も安全な代替。** アップロードを使わず、private リポジトリからビルドする（[ADR-0121](0121-github-app-private-repository-deploy-installation-tokens-and-git-credential-api.md)）。
- アップロードは利用者のストレージのクォータに数えない。上限は大きさと1日の削除だけで、回数の上限はAPIの頻度制限による。
- アップロードは1日で削除する規則を設定する（削除されることの観測はしていない）。削除された後は、同じ参照のビルドは失敗する。
- `BUILD_CONTROLLER_SOURCE_FETCH_URL`が空（本番の既定）で、Build Podが公開エンドポイントから直接取得する経路は未確認（Kindは上書きで確かめた）。Build Podはアプリ向けの外向き許可の対象外なので、同じクラスタではTraefikの`web`エントリポイントを設定することを勧める。
- ワークロードクラスタ（[ADR-0097](0097-multi-cluster-workload-clusters-for-execution-platform-scale.md)）のBuild Podが公開エンドポイントから取得できるかは、実環境で未確認。
