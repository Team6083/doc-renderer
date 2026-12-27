// Example borrow request form: A4, any number of pages.
#import "frame.typ": *

#let team = "範例機器人隊"
#let contact = ("聯絡信箱：hello@example.com", "聯絡電話：00-0000-0000")
// The directory of this version, so that a printout tells what made it.
#let version = "v1"
#let data = json("data.json")

// No creation date, so printing the same data again gives the same file.
#set document(title: "物品借用單 " + data.number, date: none)
#show: base
#set text(size: 10pt)
#set page(
  paper: "a4",
  margin: (x: 15mm, top: 10mm, bottom: 18mm),
  // As far from the edge of the paper as on the receipt.
  footer: align(bottom, pad(bottom: 8mm, footer(
    team,
    context [第 #counter(page).display() 頁／共 #counter(page).final().first() 頁],
    [物品借用單 #version],
  ))),
)

// Typst prints nothing for a tab.
#let multiline(s) = wrap(s.replace("\r\n", "\n").replace("\r", "\n").replace("\t", "    "))
#let optional(item, key) = wrap(item.at(key, default: ""))

#header(
  team,
  small(contact.join(linebreak())),
  "物品借用單",
  "BORROW REQUEST",
  logo: data.at("showLogo", default: true),
)

#fields(
  columns: (33mm, 1fr, 33mm, 1fr),
  label("單號", "NO."), strong(data.number),
  label("日期", "DATE"), data.issueDate,
  label("借用單位", "UNIT"), wrap(data.borrowerUnit),
  label("借用期間", "PERIOD"), [#data.startDate 至 #data.endDate],
  label("聯絡人", "CONTACT"), wrap(data.contactName),
  label("聯絡電話", "PHONE"), wrap(data.contactPhone),
  label("包裝方式", "PACKING"), table.cell(colspan: 3, wrap(data.packaging)),
)

#v(1mm)

#set table.cell(breakable: false)
#table(
  columns: (9mm, 1fr, 16mm, 27mm, 24mm, 27mm, 32mm),
  align: (x, y) => if y == 0 or x in (0, 2) { center + horizon } else { left + horizon },
  stroke: (x, y) => (top: rule, bottom: rule),
  inset: (x: 1.6mm, y: 1.8mm),
  fill: (x, y) => if y == 0 { shade },
  table.header(..("#", "品名", "數量", "料號", "廠商", "廠商料號", "備註").map(strong)),
  ..data
    .items
    .enumerate()
    .map(((i, item)) => (
      str(i + 1),
      wrap(item.name),
      str(item.quantity),
      optional(item, "partNumber"),
      optional(item, "vendor"),
      optional(item, "vendorPartNumber"),
      optional(item, "note"),
    ))
    .flatten(),
)
#align(right)[共 #data.items.len() 項]

#v(1mm)
// Sticky: the heading stays with the note, and the note with the signatures, so
// that no page has signature lines only.
#block(sticky: true, label("備註", "NOTE"))
#block(sticky: true, {
  let note = data.at("note", default: "")
  if note.trim() == "" [無] else { multiline(note) }
})

#v(12mm, weak: true)
#block(breakable: false, width: 100%, inset: (top: 8mm), grid(
  columns: (1fr, 1fr),
  column-gutter: 10mm,
  signature("借用人簽名", "BORROWER"), signature("承辦人簽名", "HANDLED BY"),
))
