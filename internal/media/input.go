// Package media holds input restrictions shared by FFmpeg and ffprobe.
package media

// Demuxers excludes playlist, concat and image-sequence formats which could
// redirect a media operation to an unrelated file.
const Demuxers = "mov,mp4,m4a,3gp,3g2,mj2,matroska,webm,avi,flv,asf,mpegts,mpeg,mpegvideo,ogg,rm,mxf,dv,h264,hevc,av1,nut,m4v"
