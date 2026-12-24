// Example receipt: one A4 page with two identical halves.
#import "@preview/tiaoma:0.4.0": barcode

#let team = "範例機器人隊"
#let data = json("data.json")

// No creation date, so printing the same data again gives the same file.
#set document(title: "收據 " + data.number, date: none)
#set page(paper: "a4", margin: 0pt)
#set text(font: "Noto Sans CJK TC", fallback: false, lang: "zh", region: "TW", size: 13pt)

// Lets long runs without spaces or hyphens wrap anywhere. Shorter runs are left
// alone: the zero-width spaces end up in text copied from the PDF.
#let wrap(s) = s.replace(regex("[!-,.-~]{16,}"), m => m.text.clusters().join("\u{200b}"))

// "1234567" -> "1,234,567"
#let thousands(s) = s.rev().clusters().chunks(3).map(c => c.join()).join(",").rev()

#let half = block(width: 100%, height: 50%, breakable: false, inset: (x: 22mm, top: 12mm, bottom: 12mm))[
  #align(right, barcode(data.number, "Code128", height: 17mm))
  #v(1mm)
  #align(center)[
    #text(size: 17pt, weight: "bold", team)
    #v(-1mm)
    #text(size: 15pt, weight: "bold")[收據 RECEIPT]
  ]
  #v(3mm)
  #par(leading: 0.75em)[
    茲收到 #strong(wrap(data.className))　#strong(wrap(data.payerName)) 同學繳交「#wrap(data.itemName)」款項，共計新台幣 #strong(thousands(data.amount)) 元整。
  ]
  #place(bottom + left, grid(
    columns: (auto, 60mm),
    align: bottom,
    column-gutter: 2mm,
    [收款人簽名：], line(length: 100%, stroke: 0.6pt),
  ))
  #place(bottom + right)[#data.year 年 #h(12mm) 月 #h(12mm) 日]
]

#place(top + left, half)
#place(top + left, dy: 50%, half)
#place(top + left, dy: 50%, line(length: 100%, stroke: 0.6pt))
