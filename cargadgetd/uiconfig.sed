# D4RKSIDE's change to cargadgetd's internal/session/md.go: answer a head
# unit's "update UI config" request on the video channel with the same
# config. A Ford (SYNC 4) sends one after the video starts and shows nothing
# while it goes unanswered; cargadgetd only logged it.
/^\t\t\treturn m.onVideoFocus(channel, body)$/a\
\t\tcase MediaUpdateUIConfigRequest:\
\t\t\tm.log.Printf("update ui config request body=%x - replying with the same config", body)\
\t\t\treply := frame.PutU16(nil, MediaUpdateUIConfigReply)\
\t\t\treply = append(reply, body...)\
\t\t\tm.enqueueAsync(channel, frame.FlagBulk|frame.FlagEncrypted, reply)\
\t\t\treturn nil
