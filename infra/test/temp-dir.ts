import * as fs from 'fs';
import * as path from 'path';

// Each test file synths, and every App with no outdir writes a cdk.out* folder under os.tmpdir(). Pointing
// os.tmpdir() at one folder per test file and removing that folder after the file gathers every such folder, whichever
// test made it. The core os module object is shared with aws-cdk-lib, while process.env inside a jest test is a copy,
// so the redirect is on os.tmpdir itself.
const os: typeof import('os') = jest.requireActual('os');
const tmpdir = os.tmpdir;
const own = fs.mkdtempSync(path.join(tmpdir(), 'ceap-jest-'));
os.tmpdir = () => own;

afterAll(() => {
  os.tmpdir = tmpdir;
  fs.rmSync(own, { recursive: true, force: true });
});
