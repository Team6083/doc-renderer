// Example receipt: one A4 page with two copies, identical except for their label.
#import "@preview/tiaoma:0.4.0": barcode

#let team = "範例機器人隊"
#let data = json("data.json")

// No creation date, so printing the same data again gives the same file.
#set document(title: "收據 " + data.number, date: none)
#set page(paper: "a4", margin: 0pt)
#set text(font: "Noto Sans CJK TC", fallback: false, lang: "zh", region: "TW", size: 12pt)

// Lets long runs without spaces or hyphens wrap anywhere. Shorter runs are left
// alone: the zero-width spaces end up in text copied from the PDF.
#let wrap(s) = s.replace(regex("[!-,.-~]{16,}"), m => m.text.clusters().join("\u{200b}"))

// "1234567" -> "1,234,567"
#let thousands(s) = s.rev().clusters().chunks(3).map(c => c.join()).join(",").rev()

#let fields = (
  ("付款人", data.payerName),
  ..if "className" in data { (("班級", data.className),) },
  ("款項", data.itemName),
)

#let copy(label) = block(width: 100%, height: 50%, breakable: false, inset: (x: 15mm, top: 10mm, bottom: 12mm))[
  // A scanner needs blank space of ten times the narrowest bar on both sides of
  // the barcode: at most 10.2 mm with 8 digits, the widest bars the schema allows.
  // The gutter keeps 11 mm free on the left, the page margin more on the right.
  #grid(
    columns: (1fr, 80mm),
    column-gutter: 11mm,
    [
      // Space reserved for the logo.
      #block(height: 1.98cm, below: 2mm)
      #text(weight: "bold", team)
    ],
    // All three are needed: with a width alone, short numbers get very tall
    // bars. The height includes the number below the bars.
    barcode(data.number, "Code128", width: 80mm, height: 20mm, fit: "stretch"),
  )
  #v(1mm)
  #grid(
    columns: (1fr, auto, 1fr),
    align: (left, center, right + horizon),
    [], text(size: 18pt, weight: "bold")[收據 RECEIPT], box(stroke: 0.8pt, inset: (x: 3mm, y: 1.8mm), strong(label)),
  )
  #v(2mm)
  #grid(
    columns: (20mm, 1fr),
    row-gutter: 3.5mm,
    ..fields.map(((name, value)) => (strong(name), wrap(value))).flatten(),
  )
  #v(2mm)
  #align(center, text(size: 25pt, weight: "bold")[新台幣 \$#thousands(data.amount) 元整])
  #place(bottom + left, grid(
    columns: (auto, 65mm),
    align: bottom,
    column-gutter: 2mm,
    [收款人簽名], line(length: 100%, stroke: 0.6pt),
  ))
  #place(bottom + right)[#data.year 年 #h(12mm) 月 #h(12mm) 日]
]

#place(top + left, copy("收執聯"))
#place(top + left, dy: 50%, copy("存根聯"))
#place(top + left, dy: 50%, line(length: 100%, stroke: (thickness: 0.6pt, dash: "dashed")))
