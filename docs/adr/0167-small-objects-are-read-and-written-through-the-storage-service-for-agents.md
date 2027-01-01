# ADR-0167: 小さいオブジェクトは、S3クライアントを持たない利用者のためにStorage ServiceのRPCでも読み書きできる

**Date**: 2026-12-17
**Status**: accepted
**Deciders**: lon9, Claude
**Amends**: [ADR-0101](0101-web-console-browses-buckets-as-an-s3-client-with-per-access-credentials.md)のAlternative 1（Storage Serviceにオブジェクト用のRPCを足さない）

## Context

エージェントがMCPだけで作業する場合、結果をファイルとして残す手段が無かった。バケットは作れるが、中身の読み書きはS3 APIで、MCPだけのクライアントはS3の署名を作れない。評価の実行では、結果の保存先がTopic、Config、Secretの説明欄に分かれた（[agent-platform-implementation-todo.md](../todo/agent-platform-implementation-todo.md)の「10体の並列実行」）。

ADR-0101は、Web ConsoleをS3クライアントにし、Storage Serviceにオブジェクト用のRPCを足さないと決めた。理由は、データプレーンをサービスに通さないことである。この理由は、S3クライアントを持てる利用者には今も当てはまる。

## Decision

1. `StorageService`に`PutObject`、`GetObject`、`ListObjects`を足し、MCPに公開する。**削除は足さない**
2. **1件は256KiBまで**（書き込みも読み出しも）。大きいものは、これまでどおり`GetStorageCredentials`とS3クライアントを使う。データプレーンの主な経路は変えない
3. 権限は`storage.objects.read`／`storage.objects.write`（この経路を開く）と、`storage.data.read`／`storage.data.write`（中身に触れる）の**両方**を要求する。専用のキーだけにすると、`storage.data.*`を持たない主体の別の抜け道になる
4. `storage-admin`は、自分の管理用の鍵でオブジェクトを読み書きしない。呼び出しごとに、対象のバケットと操作に絞ったSTSの一時資格情報（15分）を作り、それでS3を呼ぶ。テナントの分離は、これまでのセッションポリシー（[ADR-0066](0066-storage-service-assumes-role-with-own-credentials-not-webidentity.md)）のままになる
5. キーは、空、`.`、`..`のセグメントと制御文字を拒否する。SeaweedFSはキーをファイラのパスとして持つためである。途中のディレクトリ名が`.uploads`か、`.versions`で終わるキーも拒否する。SeaweedFSがマルチパートと版の保存に使う名前で、書けて読めても一覧に出ない（2026-12-17に実機の結合テストで確認）
6. 監査に`storage.object.put`／`storage.object.get`を残す。キーと大きさを記録し、中身は記録しない。一覧は記録しない
7. 応答と要求の中身は、UTF-8なら`text`、それ以外は`data`（bytes）にする。エージェントがbase64を読まずに済むようにする

## Alternatives Considered

### 署名付きURLを返す
- **Pros**: データがサービスを通らない。大きいファイルを扱える
- **Cons**: URLへ送る手段（シェルやHTTP）が要る
- **Why not**: 対象はMCPのツールだけを持つエージェントである

### Taskに成果物の欄を足す
- **Pros**: 最も狭い。バケットの中身に触れない
- **Cons**: Taskは閉じて90日で消える。ファイル一般は扱えない
- **Why not**: 成果物を作業より長く残せない

## Consequences

### Positive
- MCPだけで、結果を保存して後で読める
- CLIにも`minerva buckets objects list|get|put`ができ、S3クライアント無しで小さいファイルを扱える

### Negative
- ADR-0101の「データはサービスを通らない」に、256KiB以下の例外ができる。`storage-admin`はバケットの中身を中継する
- MCPのエージェントが、利用者のロールで読めるProject内のバケットの中身を読み書きできる。**読み取りだけの同意でも中身を読める**（変更前は、資格情報を返す`get_storage_credentials`が変更の同意を要るので、読み取りだけでは中身に届かなかった）。塞ぐ場合は、`GetObject`と`ListObjects`に`requires_write`を付ける

### Risks
- 上書きはできる。バージョニングが常に有効なので前の版は残るが、このRPCからは読めない（S3 APIで読む）
- 悪意ある指示を受けたエージェントが、読んだ中身を別の場所へ書き写す経路になりうる。範囲は利用者の権限の中に収まる。エージェントから外してよい利用者には`storage.objects.*`を持たないカスタムロールを使う
- `text/plain`などの`content_type`は利用者が指定する。ConsoleはADR-0101のとおり添付としてダウンロードするので、内容をConsoleのオリジンで表示しない
