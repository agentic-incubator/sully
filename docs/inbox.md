# Keeping list mail out of the Inbox

sully reads your mail; it never moves it. If you want newsletters, sales and notices to stop
landing in your Inbox, you set that up yourself, once, on Gmail's or Outlook's own settings page.
sully then helps in three ways: it writes Gmail's filters for you, it tells you how the rule is
doing, and its views and briefs still show that mail wherever it lands.

## Your two choices, per account

| Choice | What happens |
| --- | --- |
| **Only list mail skips the Inbox** (recommended) | Newsletters, sales and notices go straight to All Mail (Gmail) or Archive (Outlook). Mail from people still reaches the Inbox. On Gmail, senders of sign-in codes, receipts, deliveries and bookings are left out of the filters, so they reach it too. Outlook's rule cannot tell them apart: a receipt that has an unsubscribe link goes to Archive (see [Outlook](#outlook)). |
| **Leave the Inbox alone** | Nothing changes. sully works the same either way. |

There is no "everything skips the Inbox" choice. A rule like that also hides sign-in codes, and
you would have to go looking for them.

Before you choose, know two things:

- **Phone alerts stop** for mail that skips the Inbox. Most phones only alert for the Inbox.
- **Outlook's Junk filter runs first.** Some list mail goes to Junk before any rule sees it. Look in
  Junk now and then.

Tell sully what you chose, so `sully doctor` and the brief describe your Inbox correctly:

```sh
sully config set inbox.bulk dana@example.com,dana@example.net
```

List every account that has the rule, separated by commas. To take one out, set the list again
without it.

## Gmail

Gmail's filters cannot look at the hidden lines that mark list mail, so a Gmail filter has to name
the senders. That list is different for everyone, so sully writes it from your own mail:

```sh
sully subs --gmail-filters ~/Desktop/gmail-filters.xml
```

sully writes one file per Gmail account. With more than one, the account goes into the file name,
like `gmail-filters-dana@example.com.xml`. It lists the senders in families, each with a label:

| Family | Label | What is in it |
| --- | --- | --- |
| Newsletters | `sully/Newsletters` | Mail you subscribed to for what it says |
| Promotions | `sully/Promotions` | Sales, offers, event and travel deals |
| Developer | `sully/Developer` | Code hosts, builds, cloud services. Only GitHub gets exceptions: its review requests, mentions, assignments and security alerts still reach the Inbox. Other code hosts' notices are hidden whole |
| Community | `sully/Community` | Groups, forums, mailing lists people write to |
| Jobs | `sully/Jobs` | Job boards and career sites |
| Product news | `sully/Product news` | Apps and tools writing about themselves |
| Other lists | `sully/Other lists` | Everything else with a list header. Read this one closely |

sully leaves out:

- any sender whose mail ever looked like a sign-in code, a receipt, a delivery or a booking (a sale
  that only mentions orders or shipping still counts as a sale);
- schools and public offices;
- the senders on its keep list: some banks, meeting and work apps, account-security notices, and
  messages from people sent through a social network.

That keep list is short. **Read the senders the command prints before you import.** A bank or a
service sully does not know can end up in Other lists.

To import, in Gmail on the web:

1. Open **Settings** (the gear), then **See all settings**, then **Filters and Blocked Addresses**.
2. At the bottom, choose **Import filters**, pick the file, and choose **Open file**.
3. Untick any filter whose family you want to keep in the Inbox.
4. To move the list mail already in your Inbox too, tick **Apply new filters to existing email**. The
   command printed how many messages in the Inbox now each family would move.
5. Choose **Create filters**.

New senders reach the Inbox until you run the command again and import the new file. Before you
import a newer file, delete sully's old filters: they are the ones that apply a `sully/` label.
Gmail adds an imported filter beside the old one rather than replacing it.

## Outlook

Outlook's rules can look at the hidden lines, so one rule does it for everyone:

1. In Outlook on the web, open **Settings**, then **Mail**, then **Rules**, and choose
   **Add new rule**.
2. Name it, for example "sully list mail".
3. Condition: **Message header includes**, with the words `List-Unsubscribe` and `List-Id`.
4. Action: **Move to** the **Archive** folder.
5. Exception: **Recipient address includes** `review_requested@noreply.github.com`,
   `mention@noreply.github.com`, `team_mention@noreply.github.com`, `assign@noreply.github.com` and
   `security_alert@noreply.github.com`, so GitHub requests that need you still reach the Inbox.
6. Tick **Stop processing more rules**, then **Save**.
7. To move the list mail already in your Inbox, choose **Run rule now** next to it.

This rule catches every message with those lines, a little more than sully's own "safe to hide"
set: a receipt that offers a way to unsubscribe goes to Archive too. Your views and briefs still
show it.

## Is it working?

```sh
sully doctor
```

For each account, sully counts the list mail of the last 7 days: how much kept out of the Inbox and
how much reached it. For Gmail it also says how many senders no filter covers yet. It warns only
when nearly all of it reached the Inbox of an account you said has the rule, or most of it kept out
of an account you said to leave alone. With fewer than 5 messages it says it is too early to tell.

It also checks that your mail app downloaded All Mail (Gmail) or Archive (Outlook). sully can only
find and brief mail your mail app downloaded.

## Undoing it

- **Gmail:** in **Filters and Blocked Addresses**, tick the filters that apply a `sully/` label and
  choose **Delete**. Then, if you like, delete the `sully/` labels. The mail stays in All Mail.
- **Outlook:** in **Rules**, delete the rule. The mail stays in Archive.
- Then take the account out of `inbox.bulk`.

## Not yet tried on a live settings page

These steps follow Gmail's and GitHub's own documentation and the trials sully's maintainer ran,
but have not yet been seen working end to end. They are checked before release:

- importing a file with GitHub's exceptions (`-cc:`), list names (`list:`) and long sender lists;
- whether importing creates the `sully/` labels by itself;
- the longest filter Gmail accepts;
- Outlook's two-word header condition, its recipient exception, and **Run rule now**;
- the Gmail **Show in IMAP** setting and Mail's **Synchronize** step that `sully doctor` suggests.
