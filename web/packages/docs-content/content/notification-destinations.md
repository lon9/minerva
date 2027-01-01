# Sending notifications to Slack or Discord

A Project's notifications normally show up in the notification bell of the Console. A
**destination** also sends them to a Slack or Discord channel through an incoming webhook, so
the people who watch the channel see them without opening the Console.

## Before you start

- Create an incoming webhook in Slack (`https://hooks.slack.com/services/...`) or Discord
  (`https://discord.com/api/webhooks/...`). Only these two hosts are accepted, over HTTPS.
- You need `notification.destinations.create`, `update` and `delete` on the Project to create, change or
  delete a destination, and `notification.destinations.read` to list them.

## Register a destination

The webhook URL is a secret. Pass it through a file or standard input, never as a flag value, so it
does not land in your shell history:

```sh
minerva notifications destinations create team-alerts --channel slack --webhook-url-file ./webhook.txt
```

Registering does not contact the webhook. Verify it:

```sh
minerva notifications destinations test team-alerts
```

The command exits non-zero when the message did not arrive and prints the HTTP status the
destination answered with. The same screen exists in the Console, under the Project's
notifications.

## Choose what is sent

By default a destination receives every notification of the Project. Narrow it down:

```sh
minerva notifications destinations update team-alerts --min-severity warning
minerva notifications destinations update team-alerts --event-type-prefix database. --event-type-prefix build.
minerva notifications destinations update team-alerts --clear-event-type-prefixes
```

`--min-severity` is one of `info`, `warning` or `error`. An event type filter matches by prefix.

## What is shown, and what is not

`list` and `get` show the channel, the host and the last four characters of the URL (a
fingerprint, enough to tell two webhooks apart). **The URL itself is never shown again**, in the
CLI, the Console, the API or the audit log. To rotate it, for example after a leak:

```sh
minerva notifications destinations update team-alerts --webhook-url-file ./new-webhook.txt
```

Message text is sanitized before it is sent: mass mentions such as `@everyone` and `<!channel>`
are neutralized, and Discord messages are cut at 2000 characters.

## Delivery and automatic disabling

Notifications are sent one at a time per destination. A failed delivery is retried with a growing
delay (up to 8 attempts, about an hour in total), and a `429` answer's `Retry-After` is honoured.
Errors that retrying cannot fix, such as a deleted webhook (`404`, `401`, `403`), fail at once.

When **5 deliveries in a row** fail, minerva switches the destination off so a dead webhook does
not keep failing, and it adds a notification to the bell of the person who created it. The
reason is shown by `get` and in the Console. After replacing the webhook, switch it back on:

```sh
minerva notifications destinations update team-alerts --webhook-url-file ./new-webhook.txt --enable
```

`--enable` also clears the failure count. Use `--disable` to pause a destination on purpose, and
`delete --yes` to remove it.
