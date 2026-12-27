// The frame that all documents of the team share: header, footer, field table,
// signature lines and text settings. Every template version has its own copy, so that a
// change for a new version never alters documents of a published one.

#let base(body) = {
  set text(font: "Noto Sans CJK TC", fallback: false, lang: "zh", region: "TW", size: 11pt)
  body
}

#let rule = 0.5pt
#let shade = luma(238)
#let small(body) = text(size: 8pt, body)

// Text that wraps anywhere rather than leaving its column. Typst does not break
// inside a word, a part number or a row of punctuation, so runs that are too
// wide for the column get zero-width spaces: after hyphens, and between all
// characters where that is not enough. Other text is left alone, because the
// zero-width spaces end up in text copied from the PDF.
#let wrap(s) = layout(size => {
  // Within a longer text, punctuation also sticks to the character on either side.
  let fits(run) = measure(run).width + if run == s { 0pt } else { 2em.to-absolute() } <= size.width
  s
    .replace(regex("[\u{a0}\u{2007}\u{202f}]"), " ") // no-break spaces
    .replace(regex("[^\p{Han} \n]{4,}"), m => if fits(m.text) { m.text } else {
      m.text.split(regex("-")).map(p => if fits(p) { p } else { p.clusters().join("\u{200b}") }).join("-\u{200b}")
    })
})

// A Chinese label with its English translation.
#let label(zh, en) = [#text(size: 10pt, weight: "bold", zh)#h(1.5mm)#text(size: 7pt, en)]

// Logo and team on the left, the name of the document on the right, above a rule.
#let header(team, details, title, title-en, logo: true) = {
  grid(
    columns: (auto, 1fr, auto),
    align: (left + horizon, left + horizon, right + horizon),
    // Space reserved for the logo.
    if logo { block(width: 35mm, height: 1.98cm) },
    [#text(size: 14pt, weight: "bold", team) \ #details],
    [#text(size: 22pt, weight: "bold", tracking: 6pt, title) \ #text(size: 9pt, tracking: 3pt, title-en)],
  )
  v(-1mm)
  line(length: 100%, stroke: 1.4pt)
}

// Team on the left, version of the template on the right.
#let footer(team, middle, version) = small(grid(
  columns: (1fr, 1fr, 1fr),
  align: (left, center, right),
  team, middle, version,
))

// Labels and values in turn. Every other column is a shaded label.
#let fields(columns: (), ..cells) = table(
  columns: columns,
  align: left + horizon,
  inset: 3mm,
  stroke: (x, y) => (top: rule, bottom: rule),
  fill: (x, y) => if calc.even(x) { shade },
  ..cells,
)

// A label with a line to sign on, as wide as the space it is in.
#let signature(zh, en) = grid(
  columns: (auto, 1fr),
  align: bottom,
  column-gutter: 2mm,
  label(zh, en), line(length: 100%, stroke: 0.6pt),
)
