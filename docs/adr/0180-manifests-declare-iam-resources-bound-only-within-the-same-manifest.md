# ADR-0180: マニフェストはIAMの種類を扱い、付与の相手を同じマニフェストで宣言したものに限る

**Date**: 2026-12-22
**Status**: accepted
**Deciders**: lon9, Claude

## Context

テンプレート（[ADR-0179](0179-web-console-provisioning-through-a-manifest-service-with-registered-templates.md)）で実際のアプリを展開すると、ServiceAccount、カスタムロール、RoleBinding、Workload Identityの紐づけを、適用の後に`minerva iam`で手作業する必要がある（[agent-orchestrator-design.md](../design/agent-orchestrator-design.md) 9章）。

これをマニフェストで扱うと、「テンプレートの作者が決めた権限が、適用する管理者の権限で、ワークロードに付く」経路が開く。適用者が持たない権限は付けられない（`CreateRoleBinding`と`CreateCustomRole`が検査する）が、次は防げない。

- 適用者が持つ権限を、適用者が意図しない相手（利用者、グループ、作者のワークロード）に付ける
- 同じ名前の既存のServiceAccountやロールに便乗して、作者のワークロードに既存の権限を持たせる。あるいは、作者の権限を既存の持ち主に足す

## Decision

1. **マニフェストの種類に`ServiceAccount`、`Role`（カスタムロール）、`RoleBinding`、`WorkloadIdentityBinding`を足す**。`minerva apply`と`manifest`サービスの両方で使える。
   - `ServiceAccount`と`Role`はProject直下、名前はProject内で一意。`Role`の`spec`は`permissionKeys`。
   - `ServiceAccount`は静的な資格情報（client_id／client_secret）を**発行しない**。マニフェストで作るServiceAccountは、Workload Identityでだけ使える。
   - `RoleBinding`は`refs.serviceAccount`と`refs.role`を持つ。`WorkloadIdentityBinding`はEnvironment内の種類で、`refs.serviceAccount`と、`refs.application`／`refs.function`／`refs.job`のどれか1つを持つ。`metadata.name`はマニフェスト内の識別子で、サーバーには保存しない。同一性は、付与の相手の組（ServiceAccountとロール、ServiceAccountとワークロード）である。
2. **付与の相手は、同じマニフェストで宣言したものに限る**。
   - `RoleBinding`の相手はServiceAccountだけで、そのServiceAccountを同じマニフェストで宣言する。利用者、グループ、`project-agent`には付けられない。
   - `WorkloadIdentityBinding`のServiceAccountとワークロードは、どちらも同じマニフェストで宣言する。
   - `refs.role`は、同じマニフェストの`Role`か、組み込みのロール（basic／predefined）を指す。宣言していないカスタムロールは指せない。中身を他の人が後から変えられるためである。
3. **他の管理元のServiceAccountとロールには触れない**。`ServiceAccount`と`Role`に`labels`（予約キー`paas.dev/managed-by`だけ。[ADR-0130](0130-declarative-apply-with-names-field-mask-updates-and-etag.md)決定16）を足す。同じ名前のものが既にあり、印が自分の管理元と違う（印が無い場合を含む）ときは、`plan`の時点で失敗し、何も書かない。`--adopt`でも取り込めない。
4. **付与の内容を`plan`で示す**。`plan`の警告に、付く権限キー、紐づけるワークロード、対象のServiceAccountが既に持つロールと紐づけ、更新するロールをマニフェスト外の相手が使っていることを出す。新しい紐づけは、そのServiceAccountが持つことになる全ロールと権限キーを出す（RoleBindingが新しくなくても出す）。この内容は`plan`のハッシュに含めるので、確認後に変われば`ApplyManifest`は`ABORTED`で止まる。CLIも、確認後に付与の内容が変われば何も書かずに止まる。`WorkloadIdentityBinding`は、そのServiceAccountの`RoleBinding`と、宣言したすべての`Role`の後に書く。途中で止まっても、ワークロードに`plan`に無い権限が付かないようにするためである。`Role`は`permissionKeys`を必須にする。省略すると差分を取らず、付く権限を示せないためである。
5. **権限の検査は各サービスに任せる**。`manifest`サービスは利用者のトークンを転送するだけで、権限は増えない。`iam.*`の権限はadminの階層なので、Writerは適用できない。ServiceAccountを含むマニフェストは`plan`の時点で拒否される（`Role`だけの場合は、書き込みで拒否される）。
6. **`prune`と`export`の対象にしない**。テンプレートの新しい版から消えた付与は残るので、`minerva iam`で取り消す。
7. **AI設計では扱わない**。AIが権限の付与を提案し、そのまま適用される経路は作らない。

## Alternatives Considered

### Alternative 1: 扱わない
- **Pros**: 権限の経路が増えない。最も安全
- **Cons**: テンプレートを適用した後に、毎回IAMの手作業が残る
- **Why not**: テンプレートの目的（1回の操作で作る）を満たせない

### Alternative 2: 既存のServiceAccountやロールの参照を許す
- **Pros**: 運用中のServiceAccountを再利用できる
- **Cons**: 作者が自分のイメージを、強い権限を持つ既存のServiceAccountに結び付けられる。歯止めは画面の確認だけになる
- **Why not**: テンプレートの作者を信用しないと使えなくなる

### Alternative 3: 印を付けず、既存のServiceAccountが宣言より多くの権限を持たないときだけ再利用する
- **Pros**: `labels`とマイグレーションが要らない
- **Cons**: 静的な資格情報の持ち主、他のProjectのRoleBinding、グループの所属は、この比較で捉えきれない
- **Why not**: 抜けが残る

## Consequences

### Positive
- ServiceAccountを使うアプリを、テンプレートの適用1回で展開できる
- マニフェストが作るServiceAccountに、長期の資格情報が生まれない

### Negative
- 手で作った既存のServiceAccountやロールは、マニフェストに取り込めない（別の名前にするか、作り直す）
- 消した付与は、自動では取り消されない

### Risks
- Ownerは、テンプレートの組み込みロール（`strategos`を含む）の付与を確認して適用できる。`plan`の権限キーを読まずに適用すると、作者のワークロードが強い権限を持つ。対策は、テンプレートの登録と公開の権限を絞ることと、適用前の表示である
- 既存のServiceAccountが他のProjectのRoleBindingで持つ権限は、`plan`に出ない（その旨を警告に出す）。このProject内の権限は、グループ経由の分も、`iam-admin`の`ListServiceAccountPermissions`（`iam.rolebinding.read`。ServiceAccountだけを指定できる）で出す（2026-12-22）。権限キーだけで、どのグループかは出ない。グループやRoleの読み取り権限（`iam.group.read`、`iam.role.read`）が無くても、その結果の権限キーは読める。存在しないServiceAccountのIDには、エラーではなく空の一覧を返す。削除を依頼したProjectでは、実効権限が絞られて返る
- マニフェストが広げるRoleを、そのServiceAccountがグループ経由で持つ場合、増えるキーはServiceAccountの行には出ない（Roleの行に、保持者としてグループが出る）
- 既にあるワークロードが別のServiceAccountに紐づけ済みの場合、`plan`は何も書かずに失敗する（2026-12-22）。ServiceAccountを作る場合で紐づけを読めないときは、「確認できない」という警告になる（既にあるServiceAccountを使う場合は、読めなければ`plan`が失敗する）。`plan`の後で別の経路から紐づけられた場合は、適用の途中で失敗する
- 既にあるApplicationに新しいイメージを`release`すると、そのApplicationの今のWorkload Identityを新しいイメージが使う。`plan`はServiceAccountと持つRoleを警告に出し、確認後に変わると適用しない（2026-12-22）。IAMの読み取り権限（ServiceAccount、紐づけ、Role）が無い適用者には「確認できない」という警告だけを出し、適用は止めない
- Jobの`buildId`、`container`、`configRef`の更新でも、紐づいたWorkload Identityを新しい内容が使う。`release`と同じ警告を出す（2026-12-22）。`volumes`の差し替えは対象にしない。Functionのコードはマニフェストで変えない
- 印は、ServiceAccountを作れる人なら偽装できる。`iam.serviceaccount.create`を含むロールは、もともと管理者相当である（IMP-24）
- 貼り付けたマニフェストの管理元は`console`で共通なので、以前に画面から作ったServiceAccountは、別の貼り付けから再利用できる。既に持つロールは`plan`に出る
