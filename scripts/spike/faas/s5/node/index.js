const ff = require('@google-cloud/functions-framework');
ff.http('hello', (req, res) => res.send('hello from node\n'));
