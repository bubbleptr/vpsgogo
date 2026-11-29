// Package theme holds the colors of docs/SPEC.md §9.2 the system theme
// does not: the four status colors (status.go). Views take every other
// color from the system theme (c.Theme()), never from literals.
package theme

// WindowBackground is the system theme's background in both appearances,
// for mygo.WindowOptions.BackgroundColor, so the window opens in the
// page's color.
const WindowBackground = "light-dark(#ffffff, #18181b)"
