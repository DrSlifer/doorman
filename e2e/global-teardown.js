// Stops the stack and deletes its /config volume. Set KEEP_STACK=1 to leave
// it running for debugging (gate on :18480, admin on :18481).
"use strict";
const { compose } = require("./helpers");

module.exports = async () => {
  if (!process.env.KEEP_STACK) compose("down", "-v", "--remove-orphans");
};
