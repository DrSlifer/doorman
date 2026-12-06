// Builds the image (unless DOORMAN_IMAGE names one already built, as in CI)
// and starts doorman plus the fake app with an empty /config.
"use strict";
const { execFileSync } = require("child_process");
const path = require("path");
const { IMAGE, compose, waitHealthy } = require("./helpers");

module.exports = async () => {
  if (!process.env.DOORMAN_IMAGE) {
    console.log(`Building ${IMAGE}…`);
    execFileSync("docker", ["build", "-t", IMAGE, path.join(__dirname, "..")], { stdio: "inherit" });
  }
  compose("down", "-v", "--remove-orphans");
  compose("up", "-d");
  await waitHealthy();
};
