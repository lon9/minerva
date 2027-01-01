カナリアで出した新しいReleaseが失敗した時、元のReleaseに戻せない。`RollbackRelease`を呼ぶと、対象が`Superseded`ではないと言って断られる。新しいReleaseがまだ成功していないので、元のReleaseは`Active`のまま、通信を受けている。

- 新しいReleaseが失敗した後、まだ`Active`の元のReleaseにも、`RollbackRelease`で戻せるようにする。新しいReleaseのロールアウトが進んでいる間は、今までどおり断る。
- 既にApplicationが指しているReleaseへのロールバックは、何も変えずに成功させる。
- `Superseded`のReleaseへのロールバックと、一度も`Active`にならなかったRelease（`Pending`、`Failed`など）を断る動きは、変えない。
- Orchestratorは、この戻し方もロールバックとして扱い、カナリアの分析を飛ばす（Canaryの`skipAnalysis`）。Canaryが、戻した後に`Succeeded`になるまでは、飛ばす設定を外さない。なったら、すぐに外す。
