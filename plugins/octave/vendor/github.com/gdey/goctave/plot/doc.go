// Package plot is the graphics object model of goctave: figures, axes and
// the series drawn in them, together with the helpers the Octave plotting
// built-ins need (line-spec parsing, colours and colormaps, automatic limits
// and ticks, histogram binning, subplot layout and a handle-graphics style
// property bag).
//
// The package depends on the standard library only and takes plain Go values
// ([]float64, strings), so it can be used without the interpreter. Rendering
// lives in the sub-package plot/svg; a host may also walk the model and draw
// it with its own toolkit, using Axes.Views for limits and ticks.
//
// A typical sequence, mirroring what the built-ins do:
//
//	st := plot.NewState()
//	ax := st.Gca()                  // creates figure 1 and its axes
//	ax.NewPlot()                    // honours hold: clears unless hold is on
//	ln := plot.NewLine(x, y)
//	spec, _ := plot.ParseLineSpec("r--o")
//	spec.Apply(&ln.LineProps)
//	ax.Add(ln)                      // assigns the next colour if none was set
//	plot.Set(ln, "LineWidth", 2.0)
//	ax.XAxis.Label.Text = "t"
//	for _, f := range st.Dirty() { /* render f */ }
//	st.MarkClean()
package plot
