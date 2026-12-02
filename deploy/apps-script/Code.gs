/**
 * x-monitor: trigger the GitHub Actions poll workflow on a schedule.
 *
 * Use this when GitHub's own `schedule` trigger does not fire for your repo
 * (see README, "If the scheduled run never happens").
 *
 * Setup:
 *   1. Project Settings -> Script properties -> add GITHUB_PAT
 *      (a fine-grained token scoped to this repo with Actions: Read and write)
 *   2. Run setupTrigger once and grant the permissions it asks for
 */

const REPO = 'OWNER/REPO';      // <-- change me, e.g. 'octocat/x-monitor'
const WORKFLOW = 'poll.yml';
const REF = 'main';

function triggerPoll() {
  var token = PropertiesService.getScriptProperties().getProperty('GITHUB_PAT');
  if (!token) throw new Error('Script property GITHUB_PAT is not set');

  var url = 'https://api.github.com/repos/' + REPO +
    '/actions/workflows/' + WORKFLOW + '/dispatches';

  var resp = UrlFetchApp.fetch(url, {
    method: 'post',
    contentType: 'application/json',
    headers: {
      Authorization: 'Bearer ' + token,
      Accept: 'application/vnd.github+json',
      'X-GitHub-Api-Version': '2022-11-28'
    },
    payload: JSON.stringify({ ref: REF }),
    muteHttpExceptions: true
  });

  var status = resp.getResponseCode();
  Logger.log('dispatch -> HTTP %s', status);
  if (status !== 204) {
    throw new Error('GitHub returned HTTP ' + status + ': ' +
      resp.getContentText().slice(0, 300));
  }
}

/** Run once to (re)install the 30-minute trigger. */
function setupTrigger() {
  ScriptApp.getProjectTriggers().forEach(function (t) {
    if (t.getHandlerFunction() === 'triggerPoll') ScriptApp.deleteTrigger(t);
  });
  ScriptApp.newTrigger('triggerPoll').timeBased().everyMinutes(30).create();
  Logger.log('trigger installed: every 30 minutes');
}
