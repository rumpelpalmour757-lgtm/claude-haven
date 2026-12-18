#include "Decision.h"
#include <assert.h>
#include <stdio.h>
int main(void) {
    HavenOrigin objects[] = {
      {false,false,0,0}, {true,false,0,0}, {true,true,501,501},
      {true,true,502,502}, {true,true,0,0}, {true,true,503,503},
      {true,true,501,502}, {true,true,502,501}
    };
    int n = 0;
    for(int app=0; app<8; app++) for(int proc=0; proc<8; proc++) {
        bool want = (app==3 && (proc==0 || proc==3)) || (app==0 && proc==3);
        assert(havenDeny(502,501,objects[app],objects[proc]) == want);
        assert(!havenDeny(501,501,objects[app],objects[proc]));
        assert(!havenDeny(0,501,objects[app],objects[proc]));
        assert(!havenDeny(502,0,objects[app],objects[proc]));
        n+=4;
    }
    assert(!havenUser(500) && !havenUser(65534) && !havenUser(UINT32_MAX));
    for (int mask=0; mask<8; mask++) {
        bool work=mask&1, owner=mask&2, matching=mask&4;
        assert(havenBound(matching,work,owner) == (mask==7));
    }
    const uint8_t original[16]={1}, removed[16]={0};
    uint8_t now[16]={1};
    assert(havenSameRecord(original,now,0,false));
    assert(havenSameRecord(original,now,1,true));
    assert(!havenSameRecord(original,now,1,false));
    assert(!havenSameRecord(original,now,0,true));
    assert(!havenSameRecord(original,now,-1,true));
    assert(!havenSameRecord(original,now,-1,false));
    assert(!havenSameRecord(removed,removed,0,false));
    assert(!havenSameRecord(original,NULL,0,false));
    for(int i=0;i<16;i++) {
        now[i] ^= 0x20;
        assert(!havenSameRecord(original,now,0,false));
        assert(!havenSameRecord(original,now,1,true));
        now[i] ^= 0x20;
    }
    const uint32_t accounts[] = {0, 500, 501, 502, 65534, UINT32_MAX};
    for (int r = 0; r < 6; ++r) for (int e = 0; e < 6; ++e) for (int c = 0; c < 6; ++c) {
        bool expected = (r == 2 || r == 3) && e == r && c == r;
        assert(havenConsoleMatch(accounts[r],accounts[e],accounts[c]) == expected);
    }
    for (int mask = 0; mask < 32; ++mask) {
        assert(havenRegistrationReady(mask&1,mask&2,mask&4,mask&8,mask&16) == (mask==7));
    }
    printf("PASS: 216 console cases + 32 registration cases\n");
    printf("PASS: %d token/UID checks + reserved identities + 8 binding and 40 directory identity cases\n",n);
    return 0;
}
