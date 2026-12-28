# Payment-Gateway Settlement Reconciler

Part of **[Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/)**: free, open-source tools for micro and small businesses in India and the Philippines.

Gateways settle a day or two later, in batches, net of their fee (MDR), the tax on that fee, refunds and chargebacks. The batches never line up one-to-one with orders. This tool answers, order by order, **were you actually paid?** It then books each payout as a journal entry with the fee and the GST or VAT on it split out for input tax credit.

It is one Go binary using only the standard library. It serves a small web page on `127.0.0.1` and keeps everything in one local JSON file. It makes no network connection of any kind.

## What it does

Import three CSV files:

1. **Your shop's order export**: one row per order, with order ID, date and amount. Payment status, method and refunded amount are used when present.
2. **The gateway's settlement report**: type, order or payment ID, gross, fee, net. Tax on fee, withholding, settlement ID, settlement date, UTR, on-hold flag and method are used when present.
3. **Your bank statement** (optional): date and a separate credit column, plus a narration or reference.

Then, for every order and every settlement line:

- **Matching.** Lines are matched by payment ID, then order ID. An ID that matches only after ignoring case, spaces and punctuation ("#1008" against "1008") is matched and shown as a look-alike. An ID that could be two orders is not matched. A line tied to no order is listed with a reason. Nothing is dropped.
- **Each order rebuilt.** Captured, fee, tax on fee, withholding, refunds, chargebacks (less reversals), net received, and money at risk.
- **Flags**, each with the rule it came from:
  - *unsettled*: no payment line, and the due date (order date + your agreement's T+N) falls inside the report's dates;
  - *not yet due*: the due date is after the report ends;
  - *before this report*: the due date is before the report starts, so look in the earlier one;
  - *short-settled*: captured less than the order, a fee above the rate you entered, or a net smaller than gross − fee − tax − withholding;
  - *held*: on hold at the gateway, so in no payout;
  - *refund problem*: refunded more than was captured (or, when the payment is in an earlier report, more than the order), more than your shop recorded, or two refunds of the same amount;
  - *charged twice?*: two payment lines on one order, or a payment on an order your shop marks cancelled;
  - queries: a UPI fee, a tax on fee that is not the set percent of the fee, withholding off the set rate, or (Philippines) a fee on a declared small merchant.
- **Payouts** grouped by settlement ID (or date + UTR) and checked against the bank. A payout is matched by its UTR or settlement ID appearing in the narration, which can detect a short payout. Failing that it is matched by exact amount within 7 days, which is labelled as amount-only. A payout missing from a statement that covers its date is flagged.
- **Journal**: one balanced entry per payout, as described below. Download it as CSV or print it.

## Who it's for

Online sellers and D2C or service MSMEs collecting through Razorpay, Cashfree, PayU (India) or PayMongo, Xendit, Maya (Philippines), and their bookkeepers. No gateway's exact report layout is claimed. Headings are matched against a list of common names, and after each import the page shows which of your headings was read as which field. If a required heading is not recognised, rename it in the CSV.

## The named rules it implements

Every figure is a setting per gateway, kept in one file (`internal/recon/profile.go`) with its source. While any figure is not ticked as confirmed, the page shows DRAFT and every exported journal row says DRAFT.

| Rule | What the tool does with it | Source | Checked |
| --- | --- | --- | --- |
| RBI Master Direction on Regulation of Payment Aggregators (15 Sep 2025, updated 11 Nov 2026): the aggregator credits the merchant as per the agreement, and the agreement states the settlement timeline. | Settlement cycle T+N is your setting per gateway, with no default. A late payout is called late against your agreement, not against an RBI T+1 rule. With no cycle entered, no order is called late or fine. | [rbi.org.in](https://www.rbi.org.in/Scripts/NotificationUser.aspx?Id=12896&Mode=0) | 2026-12-22 (law check, confirmed by a second agent) |
| UPI MDR: 0.4% above INR 2,000 at large merchants announced for 15 Oct 2026, deferred 13 Oct 2026 with no new date. | UPI rate starts at 0%. Any fee on a UPI payment is flagged as a query. | [ThePrint](https://theprint.in/economy/npci-defers-levy-of-mdr-on-upi-transactions-no-new-date-announced-for-implementation/3070301/) (secondary; no NPCI text read) | 2026-12-22 |
| GST on MDR: 18% of the fee. | Starting value for "tax on fee" (India). Each line's tax is checked against it to ±1 paisa. Booked as input IGST, or CGST + SGST halves (odd paisa to SGST), as you set from the gateway's invoice. | [Ginesys blog](https://www.ginesys.in/blog/upi-mdr-card-payment-charges-retail-stores) (secondary) | 2026-12-22 |
| VAT 12% on gross receipts from services, NIRC Section 108. | Starting value for "tax on fee" (Philippines). Booked as input VAT. | [PwC Worldwide Tax Summaries](https://taxsummaries.pwc.com/philippines/corporate/other-taxes) (secondary) | 2026-12-29 |
| RR 16-2023 as amended by RR 5-2025: e-marketplaces and digital financial service providers withhold 0.5% of gross remittances to sellers, creditable via BIR Form 2307. Nothing withheld while yearly receipts from all platforms are PHP 500,000 or less. | Withholding rate starts at 0.5% of each payment's gross. Booked as creditable withholding tax, apart from fees. Compared with the Form 2307 total you enter. A deduction after you tick the PHP 500,000 declaration is queried. | [Aureada Law](https://www.aureadalaw.com/post/bir-rmc-no-55-2026-alphalist-deadlines-for-e-marketplace-operators-and-dfsps) (law-firm note) | 2026-12-22 |
| BSP Circular 1238 (2026): from 4 Jul 2026, merchants with monthly gross receipts up to PHP 250,000 pay no fee on e-payments they receive. | If you tick that you are such a merchant, any fee on a payment dated on or after 4 Jul 2026 is flagged as a question for the gateway. It is not called illegal, because the payment types covered were not confirmed. | [Geronimo Law](https://www.geronimo.law/newsletter/instapay-pesonet-transfer-fee-waivers-bsp-circular-1238), [Kaskasan Buddies](https://www.kaskasanbuddies.com.ph/articles/bsp-circular-1238-payment-transfer-fees) (secondary; BSP site unreadable) | 2026-12-22 |

No card, net-banking, wallet or QR rate is filled in. Those come only from your agreement. A fee for a method with no rate entered is reported as *not checked*, never as fine.

**Not settled:** QR Ph technical and participation rules were not found. Nothing in the tool depends on them.

## The journal

One entry per payout, in **this tool's own working layout**: `status, date, voucher, account, debit, credit, currency, narration`. It is not the import format of Tally, Zoho Books, QuickBooks or any other package, and not a statutory form. Map the columns before importing. All account names are in `internal/recon/journal.go`.

| Account | Side |
| --- | --- |
| Bank: gateway payouts | Dr net (Cr if the payout is a net debit); when the bank statement shows the payout short or missing, Dr only what arrived |
| Payout not received in the bank: claim from the gateway | Dr the part of the net the bank statement does not show |
| Payment gateway charges (MDR) | Dr fees |
| Input IGST / CGST / SGST, or Input VAT, on gateway charges | Dr tax on fees |
| Creditable withholding tax (PH) / Tax withheld by the gateway (IN) | Dr withholding |
| Refunds to customers | Dr refunds |
| Chargebacks | Dr chargebacks less reversals |
| Gateway clearing: customer payments | Cr gross payments (your sales entries debit it) |
| Gateway adjustments: investigate | unclassified lines |
| Unexplained settlement difference: investigate | any gap between the nets and gross − deductions |

Every entry balances by construction, and a gap is never spread over the other accounts.

## Install and run

Go 1.25 or later:

```sh
go build
./payment-gateway-settlement-reconciler -addr 127.0.0.1:8080 -data ./payment-gateway-settlement-reconciler-data.json
```

Open the printed address. Under *Gateway settings*, add your gateway with the T+N and rates from your agreement and tick each one as confirmed. Then import the files under *Import files*. Tests: `go test ./...`.

**Who can read your data.** Everything (gateway settings and the full text of the imported files, including order IDs and any customer details they contain) is in the one data file given by `-data`. It is written with permissions `0600`, so only your user account on this computer (and an administrator) can read it. Nothing is logged except the address and the data file path. Exported filenames carry no order, gateway or account identifier. Delete the data file to remove everything.

## Scope and accuracy: what it does NOT do

- It reconciles; it does not make anyone compliant, and it is not tax advice. A "Settled" order means the lines in this report add up and the fee is within the rate you entered.
- It checks fees only against rates you enter. It does not know any gateway's published pricing.
- It does not know bank holidays. A payout due after a holiday can show as one day late, and the page says so.
- It reads **one** settlement report, one order export and one bank statement at a time, for one gateway. To cover a month of daily reports, export the month as one file. Orders due before the report starts are marked "before this report", not settled.
- Without a line-ID column, a line repeated by overlapping exports cannot be told from a genuine second line.
- A bank statement with one signed amount column (no separate credit column) is refused rather than guessed.
- A payout matched by amount only (no UTR in the narration) cannot reveal a short payout.
- CGST/SGST is split from the payout total, not line by line. The gateway's tax invoice is final.
- Nothing it prints is a tax invoice, an official receipt or a BIR e-invoice.
- Two-digit years, three-decimal amounts and commas that are not thousands separators are refused, not interpreted.

## Licence

MIT. See [LICENSE](LICENSE).
