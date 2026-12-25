# The map on a file

"Export" writes the map shown as a picture, as a drawing, or as tables. The dialog shows the file as it will be.

| File | For | What is chosen |
| --- | --- | --- |
| PNG | a document, a screen | the whole map or what the window shows, the colours, a background or none, the dimensions, the name, the date and the legend |
| SVG | a web page, a drawing program | the same but the dimensions; the name and the date |
| draw.io | going on with the diagram | nothing: it is a white page, and everything there can be changed |
| CSV | a spreadsheet, another program | the devices, or the links |

## One function draws both

The preview and the picture are `drawSheet` at two sizes, and what it draws is the canvas's own `topoDraw`: no second
drawing to keep like the first. It runs on a copy of the page put back afterwards, so the window keeps its view, its
names' places and what was chosen. What is chosen on the map is not on the picture; what it was set to show is: a
path, a device shown as stopped, a VLAN alone, an isolation.

`mapSheet.k`, the pixels a dp is worth, is how large what does not grow with the map is: a line's least width, the
least size at which a name is drawn, the title and the legend. It grows with the picture, so that twice as large is the
same picture finer. "Large enough to read every name" is the exception: a pixel a unit, and as large as that takes.

## A picture is drawn in tiles

A graphics card has a largest texture, 4096 a side on the smallest of them, and an A3 page is 4961. What is recorded
once is drawn a tile of 2048 at a time. A side is 16 384 pixels at most and the whole 64 million, which is a quarter of
a gigabyte while it is made. It is recorded on the window's goroutine, whose the shaper is, and drawn on another.

## No background

What is drawn half transparent comes out of Gio multiplied by its opacity in linear light. `image/png` would divide
what is encoded, which turns a half-transparent grey nearly black, so `straightOf` undoes it as it was done.

## What another program is given

draw.io is given plain text and never HTML, for which it takes a label when it is told so: a device's name is whatever
the device says. A cell of a table goes through `csvCell`, as every table here does. In Anonymous Mode the files are
masked as the window is, and the dialog says so.

A page made for paper says that it has 300 dots an inch (`pHYs`), or a document would place it at three times its size.
