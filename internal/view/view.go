// Package view generates aligned diagnostic images from picture and sound rows.
//
// Export draws a chosen frame, an optional local row range and a caller-chosen
// output size, then stamps the PNG with the read addresses, source sheets and
// coverage a recipient needs to judge the image. A zero width and height keeps
// the full-frame, scanner-native diagnostic image byte-identical to earlier
// versions; only the evidence chunk is added.
package view
