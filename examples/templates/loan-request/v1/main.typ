// Example loan request form: A4, any number of pages.
#let team = "範例機器人隊"
#let contact = ("聯絡信箱：hello@example.com", "聯絡電話：00-0000-0000")
#let form-version = "loan-request v1"

#let data = json("data.json")

// No creation date, so printing the same data again gives the same file.
#set document(title: "物品借用單 " + data.number, date: none)
#set text(font: "Noto Sans CJK TC", fallback: false, lang: "zh", region: "TW", size: 10pt)
#set page(
  paper: "a4",
  margin: (x: 18mm, top: 16mm, bottom: 20mm),
  footer: context {
    set text(size: 8pt)
    grid(
      columns: (1fr, 1fr, 1fr),
      align: (left, center, right),
      team,
      form-version,
      [第 #counter(page).display() 頁／共 #counter(page).final().first() 頁],
    )
  },
)

// Lets long runs without spaces or hyphens wrap anywhere. Shorter runs are left
// alone: the zero-width spaces end up in text copied from the PDF.
#let wrap(s) = s.replace(regex("[!-,.-~]{9,}"), m => m.text.clusters().join("\u{200b}"))
// Typst prints nothing for a tab.
#let multiline(s) = wrap(s.replace("\r\n", "\n").replace("\r", "\n").replace("\t", "    "))
#let optional(item, key) = wrap(item.at(key, default: ""))

#grid(
  columns: (1fr, auto),
  align: (left + top, right + top),
  column-gutter: 8mm,
  [
    // Space reserved for the logo.
    #block(height: 1.98cm, below: 2mm)
    #text(size: 12pt, weight: "bold", team) \
    #contact.join(linebreak())
  ],
  [
    #text(size: 20pt, weight: "bold")[物品借用單]
    #v(1mm)
    #grid(
      columns: 2,
      align: (right, left),
      column-gutter: 3mm,
      row-gutter: 2.2mm,
      [單號], strong(data.number),
      [日期], data.issueDate,
    )
  ],
)

#v(3mm)
#line(length: 100%, stroke: 0.8pt)
#v(1mm)

#grid(
  columns: (auto, 1fr, auto, 1fr),
  column-gutter: (3mm, 6mm, 3mm),
  row-gutter: 3mm,
  strong[借用單位], wrap(data.borrowerUnit), strong[借用期間], [#data.startDate 至 #data.endDate],
  strong[聯絡人], wrap(data.contactName), strong[聯絡電話], wrap(data.contactPhone),
  strong[包裝方式], grid.cell(colspan: 3, wrap(data.packaging)),
)

#v(2mm)

#set table.cell(breakable: false)
#table(
  columns: (9mm, 1fr, 13mm, 27mm, 24mm, 27mm, 32mm),
  align: (x, y) => if y == 0 or x in (0, 2) { center + horizon } else { left + horizon },
  stroke: 0.5pt,
  inset: (x: 1.6mm, y: 1.8mm),
  fill: (x, y) => if y == 0 { luma(230) },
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
#align(right)[共 #data.items.len() 件]

#v(1mm)
#strong[備註]

#{
  let note = data.at("note", default: "")
  if note.trim() == "" [無] else { multiline(note) }
}

#v(12mm, weak: true)
#block(breakable: false, width: 100%, grid(
  columns: (auto, 1fr, auto, 1fr),
  column-gutter: (2mm, 10mm, 2mm),
  align: bottom,
  inset: (top: 8mm),
  [借用人簽名], line(length: 100%, stroke: 0.6pt), [承辦人簽名], line(length: 100%, stroke: 0.6pt),
))
