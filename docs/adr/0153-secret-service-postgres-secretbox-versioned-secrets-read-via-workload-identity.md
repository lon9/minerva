# ADR-0153: テナントのSecretは専用の`secret`サービスがPostgresに`pkg/secretbox`で暗号化して持ち、実行時の読み出しはWorkload Identity経由にする

**Date**: 2026-12-06
**Status**: accepted (2026-12-09、Kindでの実機確認の後)
**Deciders**: lon9, Claude

## Context

テナントがSecretを扱う手段は、今はConfigしかない。[ADR-0078](./0078-pod-template-in-release-spec-and-environment-scoped-config-crd.md)の`ConfigRevision`は、Secretの値をEnvironment Namespaceの不変なK8s Secret（`immutable: true`）に書き込み専用で置き、Deploy時にenvとして注入する。次の要件を満たせない。

1. **ローテーションに再デプロイが要る。** 値を変えるたびに新しい`ConfigRevision`と`Release`が要る。
2. **アプリが実行時に読めない。** 値はDeploy時に静的に注入されるだけで、コードから最新のバージョンを取得する手段がない。
3. **読み出しの記録がない。** 誰（どのワークロード）がいつ読んだかを残す場所がない。
4. **値がetcdに載る。** etcdの保存時暗号化が必須の前提になり（ADR-0078、[ADR-0082](./0082-crd-source-of-truth-operations-backup-versioning-list-orphans.md)）、スナップショットにもSecretが入る。

資格情報を持つサービスはほかにもあり、それぞれ同じ型で個別に保存している。IAMのIdPクライアントシークレット（[ADR-0120](./0120-login-identity-providers-generalized-oidc-github-db-managed-envelope-encrypted-secrets.md)）、AIのBYOKキー（[ADR-0128](./0128-ai-credentials-byok-in-dedicated-ai-service.md)）、Notificationの宛先などである。共通の部品は`pkg/secretbox`（AES-256-GCM、`Keyring`による鍵世代管理、AAD、再暗号化）として既にあり、暗号の実装は足りている。足りないのは、テナントが使うSecretのリソースとAPI、読み出しの認可、監査である。

ADR-0078は、外部シークレットマネージャ（External Secrets Operator・OpenBao・Vault）を「Operatorやraftクラスタの運用が増え、IAMの権限モデルとポリシーが二重管理になる」として見送り、`SecretStore`の背後に置いて後から差し替えられるようにした。上の1〜3は、その「差し替えが必要になった時点」にあたる。技術選定の基準は「使用リソースを最小化してコスパを最大化する」ことで、運用する常駐コンポーネントを増やしたくない。

## Decision

1. **新しいサービス`secret`（`services/secret`、`cmd/secret-admin`）を作る。** テナントのSecretの保管・バージョン管理・読み出しを、このサービスだけが担う。保存先はPostgresとし、K8s Secret・etcdには置かない。外部のシークレットマネージャ（OpenBao・Vault・External Secrets Operator）は導入しない。
2. **暗号化は`pkg/secretbox`をそのまま使う。** 暗号アルゴリズムと鍵の扱いは新しく作らない。
   - AADには`project_id／secret_id／version`を入れる。暗号文を別の行・別のバージョンへコピーしても復号に失敗する。AADの部品は、名前ではなく不変のIDだけにし、各部品を長さ付きでエンコードする（`/`などの区切り文字でつなぐと、部品に区切りが入ったときに別の組が同じ列になる）。この組み立ては、呼び出し側ごとに書かず、`pkg/secretbox`に補助関数として足す。IAM・AI・Notificationの呼び出しも同じ関数に寄せる。
   - マスター鍵の参照は`secret`専用にする（`SECRET_ADMIN_SECRET_ENCRYPTION_KEY_REF`）。IAM・AIの鍵とは分け、漏えいの影響範囲を分ける。鍵の保管は`env:`／`file:`のままとし、将来の`kms:`はADR-0120の`SecretResolver`の拡張で足す（API・スキーマは変えない）。
   - ローテーションは新しい鍵世代での再暗号化とし、AIの`rotate_secret_key`と同じ型にする。
   - 行ごとのDEKを持つ二段の鍵階層は採らない。数千件の規模では再暗号化の費用が小さく、鍵階層の複雑さに見合わない。
3. **リソースは`Secret`と`SecretVersion`。**
   - `Secret`は`project_id`に属し、名前はProject内で一意とする。値は持たず、ラベルと説明だけを持つ。
   - `SecretVersion`は不変で、`version`は1から単調に増える。状態は`ENABLED`／`DISABLED`／`DESTROYED`で、`DESTROYED`は暗号文を消す。
   - 値の上限は64KiB。1つのProjectのSecret数とSecretあたりのバージョン数にも上限を設ける（Projectあたり1,000件、Secretあたり`DESTROYED`でない版が100。[設計文書](../design/secret-service-design.md)3章）。
   - `Secret`の削除は、猶予期間を置くソフトデリートにする。
4. **RPCは管理と読み出しを分ける。**
   - 管理系（`CreateSecret`、`AddSecretVersion`、`DisableSecretVersion`、`EnableSecretVersion`、`DestroySecretVersion`、`GetSecret`、`ListSecrets`、`UpdateSecret`、`ListSecretVersions`、`DeleteSecret`、`RestoreSecret`）は、値を返さない。
   - 読み出しは`AccessSecretVersion`の1つだけ。応答に値を返すのはこのRPCのみで、`latest`または明示のバージョンを指定できる。`Cache-Control: no-store`を付け、値をログ・トレース・メトリクスのラベルに出さない。
5. **読み出しの権限`secret.versions.access`は、管理系の権限（`secret.secrets.*`など）と別のキーにし、tierはadminにする**（基本ロールではstrategos＝Ownerだけが持つ。scout・tacticianは持たない）。ワークロードには、このキーだけの事前定義ロール`secret.accessor`を付与する。Ownerにも含めない案は、今のIAMでは成り立たない（admin tierより上のtierがなく、また「自分が持たない権限は付与できない」ため、誰も付与できなくなる）。権限の登録は他のサービスと同じく`PermissionSpecs`と`DescribeCatalog`（[ADR-0029](./0029-permission-tier-and-pull-based-catalog-registration.md)）で行い、ライフサイクルは`OPT_IN`とする（[ADR-0075](./0075-service-lifecycle-declaration-in-service-operator-contract.md)）。権限はProject単位で、Secret単位・Environment単位の絞り込みはv1では持たない。
6. **実行時の読み出し主体はWorkload Identityにする。** アプリは[ADR-0063](./0063-workload-identity-federation-consolidated-in-iam.md)のIAM交換で短命のMinerva access tokenを得て、`AccessSecretVersion`を呼ぶ。ロールは紐付け先のServiceAccountへの通常のRoleBindingで与え、Secret側に独自の許可リストを持たない（権限源を増やさない）。長命のトークンをPodに注入しない。
7. **ConfigからはSecretを参照で使う（後続の段階）。** `ConfigRevision`のSecretは、値の代わりに`secretRef: {name, version}`を持つ（テナントの`Secret`を指すフィールドで、プラットフォーム自身の`env:`／`file:`参照を解決する`pkg/secretref`とは無関係）。`ConfigRevision`が不変でReleaseを再現できるように、`latest`は指定できず、バージョンを固定する。解決は**ConfigRevisionの作成時**に、config-adminが呼び出し元のトークンを転送して`AccessSecretVersion`を呼び、値をK8s Secretに展開する（権限を確認せずに値を返す内部RPCは作らない）。`secretRef`を使う主体には`secret.versions.access`を要求する。Config自身のインラインのSecret値は、この段階で廃止する（pre-releaseの互換性方針により、並存させない）。
8. **すべての操作をAuditサービスへ送る。** `AccessSecretVersion`は成功・拒否の両方を、呼び出し元のprincipal（Workload Identityの場合は紐付け先のServiceAccount）とSecret・バージョンを付けて記録する。値は記録しない。
9. **Projectの削除に連動して消す。** `OnProjectDeleted`（[ADR-0074](./0074-project-lifecycle-soft-delete-and-async-cascade.md)）の受け口を持ち、当該ProjectのSecretを全て削除する。Projectを消してもSecretが残る経路を作らない。
10. **サーバー側にSecretの値のキャッシュを持たない。** SDKはメモリ上のキャッシュを**既定で有効（TTL 60秒）**にし、呼び出し側で無効にできる。キャッシュがないと、読み出し1回ごとに監査が1件出て、監査基盤の想定ピーク（全サービス合計500件/s以下）を少数のアプリで超えうる。版の無効化や権限の取り消しは、最大でTTLだけ反映が遅れる。
11. **このADRの対象外**（需要が出てから別のADRで決める）: Transit方式の`Encrypt`／`Decrypt`／`Sign`、動的Secret（DBの一時資格情報の払い出しなど）、PodへのSecretのマウントやsidecarによる無再起動のローテーション、外部KMSによるマスター鍵のラップ。

## Alternatives Considered

### Alternative 1: OpenBaoを導入し、IAMと連携する
- **Pros**: 監査デバイス・動的Secret・transit・ローテーションが成熟している。自作する暗号と鍵管理のレビュー負担が減る。
- **Cons**: raftクラスタ（HA構成）の運用、Unsealの運用、バックアップが増える。テナントごとの分離と、IAMとの権限モデルの二重管理が生じる（ADR-0078と同じ）。常駐コンポーネントが増え、省リソース方針に反する。
- **Why not**: 運用リソースを優先する判断。保管と暗号は`pkg/secretbox`で足り、必要なのは認可・API・監査である。動的Secretが要件に上がった時点で再評価する。保管先を差し替える場合は、別のADRで決める。

### Alternative 2: External Secrets Operatorで外部のストアと同期する
- **Pros**: Operatorは軽く、クラウド各社のSecretストアに接続できる。
- **Cons**: 同期先のストアが別に要り、結局どこかに保管の仕組みが要る。値はK8s Secretに載り、問題4が残る。実行時の読み出し・監査の問題も解かない。
- **Why not**: 保管先を持たないため、1〜4のどれも解決しない。

### Alternative 3: Configのまま拡張する（K8s Secretを保管先にして、取得RPCを足す）
- **Pros**: 新サービスが要らない。
- **Cons**: 値がetcdに載り続け、etcdの保存時暗号化への依存とスナップショットの扱いが残る。Environment Namespaceに紐づくため、Project単位のバージョン管理・実行時取得と合わない。ConfigRevisionの不変性（Releaseの再現性）と、値のローテーションの可変性が1つのリソースの中で衝突する。
- **Why not**: 不変の設定と可変のSecretは、性質が逆である。サービスを分け、ConfigからSecretを参照で結ぶほうが単純。

### Alternative 4: 行ごとのDEKを持つ本格的なenvelope暗号化（鍵階層）
- **Pros**: マスター鍵のローテーション時にDEKのラップだけを更新すればよい。外部KMSへの移行で、ラップ元だけを替えられる。
- **Cons**: スキーマと処理が複雑になる。数千件のSecretの再暗号化は、現状のrewrapで十分に短時間で終わる。
- **Why not**: 現時点の規模に見合わない。外部KMSを導入する段階で、`kms:`の参照と合わせて再検討する。

### Alternative 5: Tinkなどの暗号ライブラリへ置き換える
- **Pros**: 鍵セットの回転を型で表せる。外部KMSでのラップが用意されている。誤用しにくいAPIで、監査済みのライブラリとして説明しやすい。
- **Cons**: `pkg/secretbox`は暗号のプリミティブを自作しておらず、Go標準ライブラリのAES-256-GCM（`crypto/aes`・`cipher.NewGCM`）と`crypto/rand`のnonceを呼ぶ薄いラッパーである。AAD・鍵世代・再暗号化は揃い、テスト（改ざん、AADの不一致・欠落、key idとの混同、nonceの更新、鍵世代の回転）があり、カバレッジは91.5%（`go test -race`で確認、2026-12-06）。IAM・AI・Notificationが使っている。残るリスクは、呼び出し側のAADの組み立て、鍵の保管、ランダムnonceの上限であり、どれもTinkへ置き換えても消えない。置き換えると、既存3サービスの暗号文の再暗号化と依存の追加が要る。
- **Why not**: 安全性の差が小さく、移行の費用に見合わない。AADの組み立ては補助関数で、nonceの上限は件数の監視で扱う（Decision 2、Risks）。外部KMSでマスター鍵をラップする段階（Alternative 4）では、TinkのKMS連携が自然な選択肢になるため、そのときに併せて再検討する。

### Alternative 6: Configの参照をDeploy（Release）時に解決する
- **Pros**: デプロイしないConfigRevisionの値がetcdに載らない。展開前なら版の無効化が効く。
- **Cons**: ビルド後の自動Releaseには操作者がいないため、権限を確認せずに値を返す内部RPCが要る。Application・Function・Jobの各デプロイ経路に解決処理とSecretの書き込み権限が要る。`secret`の停止がデプロイを止める。
- **Why not**: 特権の経路と変更箇所が増える。作成時の解決は、今のconfig-adminがK8s Secretを書く流れのまま、本人の権限で読める。

## Consequences

### Positive
- ローテーションが、新しいバージョンを足すだけになる。再デプロイが要らない。
- 長命のSecretを環境変数に残さず、短命のトークンで読める。読み出しが監査に残る。
- 実行時に`AccessSecretVersion`で読むアプリの値は、etcdとそのスナップショットに載らない。Configの参照でenvに注入する値は、K8s Secretに展開するため載り続ける。
- 新しい常駐コンポーネントがPostgresとGoのサービス1つで済み、運用リソースを抑えられる。
- 暗号の実装は既存の`pkg/secretbox`に集約され、レビューの対象が新サービスの認可・APIに絞られる。

### Negative
- 暗号化されたSecretを、自前のサービスが保管する責任を負う。動的Secret・transitは当面ない。
- 既存の`ConfigRevision`のインラインSecretを廃止するため、呼び出し側（CLI・SDK・Console・`minerva-samples`）の更新が要る。
- ConfigRevisionの作成時に参照を解決するため、ConfigからSecretへの依存が増える。解決した値はK8s Secretに展開するので、デプロイしないConfigRevisionの値も、削除されるまでetcdに載る。参照した版を後で無効化・破棄しても、展開済みの値は残る。

### Risks
- **マスター鍵の漏えい**: `env:`／`file:`の保管では、鍵を持つPodの侵害で全Secretが復号される。外部のシークレットマネージャを使っても完全には消えない。鍵を`secret`専用に分けて影響範囲を絞り、`kms:`の導入余地を残す。
- **ランダムnonceの上限**: `pkg/secretbox`は96bitのランダムnonceを使う。同じ鍵で2^32回を超える暗号化は、nonceが衝突するおそれがあり、NISTの上限を超える。行ごとのDEKを持たず、マスター鍵で直接暗号化するため、鍵の世代ごとの暗号化回数がそのまま上限に効く。Secretの書き込みと再暗号化の回数は数千件規模では遠い値だが、鍵世代ごとの暗号化回数をメトリクスに出し、上限の1/100（約4,000万回）を超えたら新しい鍵世代へ回す運用にする。この規模を超える見込みが立ったら、Alternative 4（行ごとのDEK）へ移る。
- **読み出し権限の粒度**: Project単位のRBACしかないため、`secret.versions.access`を持つ主体はそのProjectの全Secretを読める。同じProjectの別Applicationの`ServiceAccount`に付与すれば互いのSecretも読める。分けたい単位はProjectを分ける。後で絞り込む場合は、IAMのRoleBindingにリソース条件を足す（別のADR）。Secret側に許可リストは持たない。
- **Ownerと、デプロイできる主体は値を読める**: Ownerは追加の操作なしで読める。`secret.accessor`を付与したアプリのコードを変更できる主体も、実質的に読める。読み出しは監査に残るが、監査は非同期で欠落しうる（[ADR-0048](./0048-audit-log-ingest-without-broker.md)）。
- **新サービスのセキュリティレビュー**: 認可・値の取り扱い・監査は`security-reviewer`の必須対象とする。実装前に脅威モデル（読み出し権限の昇格、値のログ漏えい、暗号文のコピー、削除後の残存）を設計文書に書く。
- **参照解決の障害**: `secret`サービスが落ちると、`secretRef`を持つConfigRevisionを作成できない。失敗は閉じる側（fail-closed）に倒し、古い値を使わない。作成済みのConfigRevisionのデプロイとロールバックには影響しない。

## Related

- 設計: [secret-service-design.md](../design/secret-service-design.md)
- 実装計画: [secret-service-implementation-todo.md](../todo/secret-service-implementation-todo.md)
