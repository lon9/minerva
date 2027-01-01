`minerva notifications list`の表を見ても、どのリソースの通知なのかが分からない。

通知の`payload`はJSONの文字列で、対象のIDが`application_id`、`function_id`、`database_id`、`build_id`、`release_id`などのキーに入っている。一覧に`TARGET`の列を足し、対象を`application/<ID>`の形（種類/ID）で表示してほしい。

- ロールアウトの通知のように、ApplicationとReleaseの両方のIDが入っている場合は、Applicationを表示する。
- 対象が分からない場合や、`payload`がJSONとして読めない場合は、空にする。エラーにはしない。
