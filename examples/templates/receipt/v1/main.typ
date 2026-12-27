// Example receipt: one A4 page with two copies, identical except for their label.
#import "@preview/tiaoma:0.4.0": barcode
#import "frame.typ": *

#let team = "範例機器人隊"
#let team-sub = "EXAMPLE TEAM"
// The directory of this version, so that a printout tells what made it.
#let version = "v1"
#let data = json("data.json")

// No creation date, so printing the same data again gives the same file.
#set document(title: "收據 " + data.number, date: none)
#set page(paper: "a4", margin: 0pt)
#show: base

// "1234567" -> "1,234,567"
#let thousands(s) = s.rev().clusters().chunks(3).map(c => c.join()).join(",").rev()

// "2500" -> "貳仟伍佰", the numerals that are hard to alter by hand. Up to twelve
// digits, the limit of the schema.
#let formal(s) = {
  let digits = "零壹貳參肆伍陸柒捌玖".clusters()
  let n = int(s)
  if n == 0 { return "零" }
  let groups = ()
  while n > 0 { groups.push(calc.rem(n, 10000)); n = calc.quo(n, 10000) }
  let out = ""
  let zero = false
  for (i, g) in groups.enumerate().rev() {
    if g == 0 { zero = out != ""; continue }
    if out != "" and g < 1000 { zero = true }
    for (unit, div) in (("仟", 1000), ("佰", 100), ("拾", 10), ("", 1)) {
      let d = calc.rem(calc.quo(g, div), 10)
      if d == 0 { if out != "" { zero = true } } else {
        if zero { out += "零" }
        zero = false
        out += digits.at(d) + unit
      }
    }
    out += ("", "萬", "億").at(i)
    zero = false
  }
  out
}

// A part of the date, or room to write it by hand.
#let date-part(key, width) = box(width: width, align(center, str(data.at(key, default: ""))))
#let copy(name, keeper) = block(width: 100%, height: 50%, breakable: false, inset: (x: 15mm, top: 10mm, bottom: 8mm))[
  #header(team, text(size: 10pt, team-sub), "收據", "RECEIPT", logo: data.at("showLogo", default: true))
  #grid(
    columns: (1fr, 60mm),
    column-gutter: 11mm,
    align: (left + horizon, center),
    [
      #label("日期", "DATE")#h(2mm)
      #date-part("year", 15mm)年#date-part("month", 11mm)月#date-part("day", 11mm)日
    ],
    {
      // A scanner needs blank space of ten times the narrowest bar on both
      // sides: at most 7.6 mm with 8 digits, the widest bars the schema allows.
      // The gutter keeps 11 mm free on the left, the page margin more on the
      // right. Both sizes and `fit` are needed: with a width alone, short
      // numbers get very tall bars.
      barcode(data.number, "Code128", width: 60mm, height: 10mm, fit: "stretch", options: (show-hrt: false))
      // Printed here because the package's own text is small and gets stretched.
      // This font, part of Typst, tells 0 from O.
      v(1.5mm, weak: true)
      text(font: "DejaVu Sans Mono", size: 12pt, data.number)
    },
  )
  #fields(
    columns: (28mm, 1fr),
    label("付款人", "PAYER"),
    wrap(if "className" in data { data.className + " " } + data.payerName),
    label("款項", "FOR"), wrap(data.itemName),
    label("金額", "AMOUNT"),
    grid(
      columns: (1fr, auto),
      column-gutter: 3mm,
      align: (left + horizon, right + horizon),
      text(size: 10pt)[新台幣#formal(data.amount)元整],
      text(size: if data.amount.len() > 9 { 15pt } else { 20pt }, weight: "bold")[NT\$ #thousands(data.amount)],
    ),
  )
  #place(bottom + left, dy: -7mm, box(width: 87mm, signature("收款人簽名", "RECEIVED BY")))
  #if data.at("showSeal", default: true) {
    place(bottom + right, dy: -5.5mm, box(
      width: 42mm,
      height: 19mm,
      stroke: (thickness: 0.4pt, dash: "dotted"),
      inset: 1.5mm,
      align(left + top, label("團隊章", "SEAL")),
    ))
  }
  #place(bottom, footer(team, [#strong(name)　#keeper], [收據 #version]))
]

#place(top + left, copy("收執聯", "付款人留存"))
#place(top + left, dy: 50%, copy("存根聯", "團隊留存"))
#place(top + left, dy: 50%, line(length: 100%, stroke: (thickness: 0.6pt, dash: "dashed")))
